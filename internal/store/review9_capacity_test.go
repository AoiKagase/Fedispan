package store

import (
	"context"
	"testing"
)

func TestReview9UndoOverflowDoesNotBlockOrdinaryAdmission(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	if _, err := s.db.Exec(`INSERT INTO messages(id,kind,body,created) VALUES('fixture-undo','Undo',x'',unixepoch());
WITH RECURSIVE n(v) AS (SELECT 1 UNION ALL SELECT v+1 FROM n WHERE v<100005)
INSERT INTO deliveries(id,message_id,recipient,recipient_follow,inbox,created,updated)
SELECT 'fixture-undo-'||v,'fixture-undo','https://destination.example/actor','https://destination.example/follow','https://destination.example/inbox',unixepoch(),unixepoch() FROM n`); err != nil {
		t.Fatal(err)
	}
	if err := s.Ingest(ctx, incoming("review9-overflow-create", "Create")); err != nil {
		t.Error("Undo overflow blocked ordinary publication", err)
	}
	if err := s.Subscribe(ctx, Member{Actor: "https://new.example/actor", Host: "new.example", Inbox: "https://new.example/inbox", FollowID: "https://new.example/follow", Target: "https://relay.example/actor"}, true); err != nil {
		t.Error("Undo overflow blocked membership approval", err)
	}
}
