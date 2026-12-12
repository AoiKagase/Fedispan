package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"example.com/fedispan/internal/federation"
)

const maxTentativeObjects = 10000
const maxTentativePerActor = 100
const maxTentativePerHost = 1000

func tentativeUpdate(ctx context.Context, t *sql.Tx, c IncomingActivity) error {
	if _, err := t.ExecContext(ctx, "DELETE FROM tentative_objects WHERE (object_ref,author) IN (SELECT object_ref,author FROM tentative_objects WHERE created<? LIMIT 1000)", now()-7*86400); err != nil {
		return err
	}
	var count, exists int
	if err := t.QueryRowContext(ctx, "SELECT count(*) FROM tentative_objects").Scan(&count); err != nil {
		return err
	}
	if err := t.QueryRowContext(ctx, "SELECT count(*) FROM tentative_objects WHERE object_ref=? AND author=?", c.Object, c.Author).Scan(&exists); err != nil {
		return err
	}
	if count >= maxTentativeObjects && exists == 0 {
		return ErrCapacity
	}
	if exists == 0 {
		var actorCount, hostCount int
		if err := t.QueryRowContext(ctx, "SELECT count(*) FROM tentative_objects WHERE author=?", c.Author).Scan(&actorCount); err != nil {
			return err
		}
		origin := "https://" + federation.Host(c.Author)
		// URL accepts an explicit :443 and root query identifiers. Match the
		// authority boundary rather than a path-only prefix; sibling domains
		// such as source.example.evil.example never share this budget.
		if err := t.QueryRowContext(ctx, "SELECT count(*) FROM tentative_objects WHERE substr(author,1,length(?))=? AND substr(author,length(?)+1,1) IN ('','/',':','?')", origin, origin, origin).Scan(&hostCount); err != nil {
			return err
		}
		if actorCount >= maxTentativePerActor || hostCount >= maxTentativePerHost {
			return ErrCapacity
		}
	}
	// No receipt/source/body is retained for an unverified pre-Create Update.
	// Repeated activity IDs cannot amplify persistent metadata for this pair.
	version := int64(0)
	if !c.Version.IsZero() {
		version = c.Version.UnixNano()
	}
	encoded := ""
	var existingType string
	if err := t.QueryRowContext(ctx, "SELECT object_type FROM tentative_objects WHERE object_ref=? AND author=?", c.Object, c.Author).Scan(&existingType); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if existingType != "" && existingType != c.ObjectType {
		return ErrConflict
	}
	if c.ObjectType == "Question" {
		if c.Question == nil || !validPoll(*c.Question) {
			return ErrForbidden
		}
		p := *c.Question
		if c.CanonicalVerified && c.ObservedQuestion != nil {
			at := int64(0)
			if !c.ObservedVersion.IsZero() {
				at = c.ObservedVersion.UnixNano()
			}
			if at > version {
				version, p = at, *c.ObservedQuestion
			} else if at == version {
				merged, _, err := pollProgress(p, *c.ObservedQuestion)
				if err == nil {
					p = merged
				} else if !pollDominates(p, *c.ObservedQuestion) {
					return err
				}
			}
		}
		var oldVersion int64
		var kind, oldEncoded string
		err := t.QueryRowContext(ctx, "SELECT version,object_type,question_evidence FROM tentative_objects WHERE object_ref=? AND author=?", c.Object, c.Author).Scan(&oldVersion, &kind, &oldEncoded)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if err == nil {
			if oldVersion > version {
				return nil
			}
			if oldVersion == version {
				if kind != c.ObjectType {
					return ErrConflict
				}
				var old federation.PollEvidence
				if err = json.Unmarshal([]byte(oldEncoded), &old); err != nil {
					return err
				}
				merged, _, err := pollProgress(old, p)
				if err != nil {
					if pollDominates(old, p) {
						return nil
					}
					return err
				}
				p = merged
			}
		}
		b, err := json.Marshal(p)
		if err != nil {
			return err
		}
		encoded = string(b)
	}
	_, err := t.ExecContext(ctx, `INSERT INTO tentative_objects(object_ref,author,version,created,object_type,question_evidence) VALUES(?,?,?,?,?,?) ON CONFLICT(object_ref,author) DO UPDATE SET version=excluded.version,object_type=excluded.object_type,question_evidence=excluded.question_evidence WHERE excluded.version>=tentative_objects.version`, c.Object, c.Author, version, now(), c.ObjectType, encoded)
	return err
}
