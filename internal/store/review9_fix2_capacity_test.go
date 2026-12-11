package store

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"
)

func TestReview9Fix2WaitingTransactionHonorsCancellation(t *testing.T) {
	s := lifecycleStore(t)
	entered, release, finished := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	go func() {
		finished <- s.tx(context.Background(), func(*sql.Tx) error { close(entered); <-release; return nil })
	}()
	<-entered
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	result := make(chan error, 1)
	go func() {
		result <- s.tx(ctx, func(*sql.Tx) error { t.Error("cancelled transaction callback ran"); return nil })
	}()
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Error(err)
		}
	case <-time.After(200 * time.Millisecond):
		t.Error("cancelled transaction waited for unrelated writer")
		close(release)
		release = nil
		<-result
	}
	if release != nil {
		close(release)
	}
	if err := <-finished; err != nil {
		t.Fatal(err)
	}
}

func TestReview9Fix2RollbackCannotPublishLowerCapacity(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	if _, err := s.db.Exec(`UPDATE deliveries SET state='sent';
 INSERT INTO messages(id,kind,body,created) VALUES('full','Announce',x'',0);
 WITH RECURSIVE n(x) AS(VALUES(1) UNION ALL SELECT x+1 FROM n WHERE x<100000)
 INSERT INTO deliveries(id,message_id,recipient,recipient_follow,inbox,created,updated)
 SELECT 'full-'||x,'full','https://destination.example/actor','old','https://destination.example/inbox',0,0 FROM n;`); err != nil {
		t.Fatal(err)
	}
	if err := s.RecountCapacity(ctx); err != nil {
		t.Fatal(err)
	}
	s.capacityChecked = time.Time{}
	err := s.tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.Exec("UPDATE deliveries SET state='cancelled' WHERE rowid IN(SELECT rowid FROM deliveries WHERE message_id='full' LIMIT 100)"); err != nil {
			return err
		}
		return s.capacity(ctx, tx, 101)
	})
	if !errors.Is(err, ErrCapacity) {
		t.Fatal("fixture must roll back after recount", err)
	}
	err = s.tx(ctx, func(tx *sql.Tx) error { return s.capacity(ctx, tx, 1) })
	if !errors.Is(err, ErrCapacity) {
		t.Fatal("uncommitted cancellation admitted beyond actual capacity", err)
	}
}
