package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestReview9FixSourceReservationPlan(t *testing.T) {
	s := lifecycleStore(t)
	var trigger string
	if err := s.db.QueryRow("SELECT sql FROM sqlite_master WHERE name='enqueue_reservation_source'").Scan(&trigger); err != nil {
		t.Fatal(err)
	}
	statement := trigger[strings.Index(trigger, "UPDATE enqueue_reservations"):]
	statement = strings.TrimSuffix(statement, " END")
	statement = strings.ReplaceAll(statement, "NEW.id", "'fixture'")
	rows, err := s.db.Query("EXPLAIN QUERY PLAN " + statement)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var a, b, c int
		var detail string
		if err := rows.Scan(&a, &b, &c, &detail); err != nil {
			t.Fatal(err)
		}
		t.Log(detail)
		if strings.Contains(detail, "SCAN enqueue_reservations") || strings.Contains(detail, "CORRELATED") {
			t.Error("reservation source cancellation scans reservations", detail)
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
}

func TestReview9FixOtherReservationPlans(t *testing.T) {
	s := lifecycleStore(t)
	for _, name := range []string{"member", "actor"} {
		var trigger string
		if err := s.db.QueryRow("SELECT sql FROM sqlite_master WHERE name=?", "enqueue_reservation_"+name).Scan(&trigger); err != nil {
			t.Fatal(err)
		}
		statement := strings.TrimSuffix(trigger[strings.Index(trigger, "UPDATE enqueue_reservations"):], " END")
		for _, field := range []string{"OLD.actor", "OLD.follow_id", "NEW.actor"} {
			statement = strings.ReplaceAll(statement, field, "'fixture'")
		}
		rows, err := s.db.Query("EXPLAIN QUERY PLAN " + statement)
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			var a, b, c int
			var detail string
			if err := rows.Scan(&a, &b, &c, &detail); err != nil {
				t.Fatal(err)
			}
			t.Log(name, detail)
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		rows.Close()
	}
}

func TestReview9FixMigrationAndCancellation(t *testing.T) {
	for _, version := range []int{18, 19} {
		t.Run(fmt.Sprint(version), func(t *testing.T) {
			s := lifecycleStore(t)
			review9WindowJobs(t, s, 128)
			if version == 18 {
				dropReview9FixtureSchema(t, s)
			}
			if _, err := s.db.Exec(fmt.Sprintf("PRAGMA user_version=%d", version)); err != nil {
				t.Fatal(err)
			}
			path, base := s.path, s.base
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
			r, err := Open(context.Background(), path, base)
			if err != nil {
				t.Fatal(err)
			}
			defer r.Close()
			var got int
			if err := r.db.QueryRow("PRAGMA user_version").Scan(&got); err != nil || got != SchemaVersion {
				t.Fatalf("schema=%d error=%v", got, err)
			}
			if _, err := r.db.Exec(`WITH RECURSIVE n(x) AS (VALUES(1) UNION ALL SELECT x+1 FROM n WHERE x<100000)
INSERT INTO enqueue_reservations SELECT 'filler-'||x,0,1,'fixture.example',0,CASE WHEN x%2=0 THEN 'held' ELSE 'released' END,0,0,'' FROM n;
INSERT INTO enqueue_reservations SELECT id,generation,1,'destination.example',0,'held',0,0,'' FROM deliveries;`); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			started := time.Now()
			if err := r.tx(ctx, func(tx *sql.Tx) error {
				_, err := tx.ExecContext(ctx, "UPDATE activity_sources SET state='cancelled' WHERE kind='Create'")
				return err
			}); err != nil {
				t.Fatal(err)
			}
			t.Log("128 source cancellations committed", time.Since(started))
			if err := r.db.QueryRow("SELECT count(*) FROM enqueue_reservations WHERE wait_kind='withdrawn'").Scan(&got); err != nil || got != 128 {
				t.Fatal("released", got, err)
			}
			for name, statement := range map[string]string{
				"member": "UPDATE members SET state='left' WHERE actor='https://source.example/actor'",
				"actor":  "INSERT INTO actor_deletions VALUES('https://fixture.example/actor','https://fixture.example/delete',unixepoch())",
			} {
				start := time.Now()
				// The two-second acceptance bound applies to the 128-source
				// commit above. These separate low-frequency plan diagnostics
				// must not inherit its already-running deadline under -race.
				if _, err := r.db.ExecContext(t.Context(), statement); err != nil {
					t.Fatal(name, err)
				}
				t.Log(name, "single trigger commit", time.Since(start))
			}
		})
	}
}
