CREATE TABLE metadata(key TEXT PRIMARY KEY,value TEXT NOT NULL);

CREATE TABLE members(actor TEXT PRIMARY KEY, host TEXT NOT NULL UNIQUE, inbox TEXT NOT NULL, follow_id TEXT NOT NULL, target TEXT NOT NULL, state TEXT NOT NULL CHECK(state IN ('pending','approved','suspended','left')), accept_delivery_id TEXT NOT NULL DEFAULT '', mode TEXT NOT NULL DEFAULT 'one_way' CHECK(mode IN ('one_way','mutual_account','mutual_server')));

CREATE TABLE receipts(id TEXT PRIMARY KEY, actor TEXT NOT NULL, kind TEXT NOT NULL, created INTEGER NOT NULL);

CREATE TABLE messages(id TEXT PRIMARY KEY, kind TEXT NOT NULL, body BLOB NOT NULL, source_actor TEXT NOT NULL DEFAULT '', source_follow TEXT NOT NULL DEFAULT '', object_id TEXT UNIQUE, created INTEGER NOT NULL, object_ref TEXT NOT NULL DEFAULT '', mode TEXT NOT NULL DEFAULT 'reference', source_activity TEXT NOT NULL DEFAULT '', original_expires INTEGER NOT NULL DEFAULT 0, sequence INTEGER NOT NULL DEFAULT 0, activity_version INTEGER NOT NULL DEFAULT 0, activity_author TEXT NOT NULL DEFAULT '', question_revision INTEGER NOT NULL DEFAULT 0);

CREATE TABLE deliveries(id TEXT PRIMARY KEY, message_id TEXT NOT NULL REFERENCES messages(id), recipient TEXT NOT NULL REFERENCES members(actor), recipient_follow TEXT NOT NULL, inbox TEXT NOT NULL, generation INTEGER NOT NULL DEFAULT 0, state TEXT NOT NULL DEFAULT 'pending' CHECK(state IN ('pending','queued','sent','dead','cancelled')), created INTEGER NOT NULL, updated INTEGER NOT NULL, last_error TEXT NOT NULL DEFAULT '');

CREATE TABLE objects(id TEXT PRIMARY KEY, author TEXT NOT NULL, source_actor TEXT NOT NULL, source_follow TEXT NOT NULL, state TEXT NOT NULL CHECK(state IN ('public','withdrawn')), updated INTEGER NOT NULL, version INTEGER NOT NULL DEFAULT 0, create_seen INTEGER NOT NULL DEFAULT 0 CHECK(create_seen IN (0,1)), create_version INTEGER NOT NULL DEFAULT 0, update_version INTEGER NOT NULL DEFAULT 0, atom_uri TEXT NOT NULL DEFAULT '', object_type TEXT NOT NULL DEFAULT 'Note' CHECK(object_type IN ('Note','Question')));

CREATE TABLE public_listing(actor TEXT PRIMARY KEY REFERENCES members(actor),follow_id TEXT NOT NULL,consented INTEGER NOT NULL DEFAULT 0 CHECK(consented IN (0,1)));

CREATE TABLE optouts(actor TEXT PRIMARY KEY,activity_id TEXT NOT NULL);

CREATE TABLE delivery_events(delivery_id TEXT NOT NULL,generation INTEGER NOT NULL,state TEXT NOT NULL CHECK(state IN ('sent','dead')),source_actor TEXT NOT NULL,source_follow TEXT NOT NULL,kind TEXT NOT NULL,finished INTEGER NOT NULL,seconds INTEGER NOT NULL, recipient TEXT NOT NULL DEFAULT '', recipient_follow TEXT NOT NULL DEFAULT '',PRIMARY KEY(delivery_id,generation));

CREATE TABLE icons(hash TEXT PRIMARY KEY,body BLOB NOT NULL);

CREATE TABLE server_metadata(actor TEXT PRIMARY KEY REFERENCES members(actor),follow_id TEXT NOT NULL,name TEXT NOT NULL,software TEXT NOT NULL,version TEXT NOT NULL,registration TEXT NOT NULL,icon_hash TEXT NOT NULL DEFAULT '',updated INTEGER NOT NULL);

CREATE TABLE queue_samples(observed INTEGER PRIMARY KEY,pending INTEGER NOT NULL,queued INTEGER NOT NULL);

CREATE TABLE activity_sources(id TEXT PRIMARY KEY,actor TEXT NOT NULL,kind TEXT NOT NULL,object_ref TEXT NOT NULL,author TEXT NOT NULL,target TEXT NOT NULL,mode TEXT NOT NULL,signature TEXT NOT NULL,state TEXT NOT NULL,version INTEGER NOT NULL,created INTEGER NOT NULL, source_actor TEXT NOT NULL DEFAULT '', source_follow TEXT NOT NULL DEFAULT '');

CREATE TABLE lifecycle_tombstones(target TEXT NOT NULL,actor TEXT NOT NULL,kind TEXT NOT NULL,created INTEGER NOT NULL,PRIMARY KEY(target,actor,kind));

CREATE TABLE lifecycle_recipients(object_ref TEXT NOT NULL,recipient TEXT NOT NULL,recipient_follow TEXT NOT NULL,PRIMARY KEY(object_ref,recipient,recipient_follow));

CREATE TABLE activity_recipients(activity_id TEXT NOT NULL,recipient TEXT NOT NULL,PRIMARY KEY(activity_id,recipient));

CREATE TABLE lifecycle_delivery_counts(kind TEXT NOT NULL CHECK(kind IN ('Create','Announce','Update','Delete','Undo')),mode TEXT NOT NULL CHECK(mode IN ('original','reference')),state TEXT NOT NULL CHECK(state IN ('sent','dead')),value INTEGER NOT NULL,PRIMARY KEY(kind,mode,state));

CREATE TABLE communication_blocks(actor TEXT PRIMARY KEY REFERENCES members(actor));

CREATE TABLE delivery_versions(delivery_id TEXT NOT NULL,generation INTEGER NOT NULL,object_ref TEXT NOT NULL,author TEXT NOT NULL,recipient TEXT NOT NULL,recipient_follow TEXT NOT NULL,version INTEGER NOT NULL,attempted INTEGER NOT NULL,http_success INTEGER NOT NULL DEFAULT 0,PRIMARY KEY(delivery_id,generation));

CREATE TABLE follow_history(id TEXT PRIMARY KEY,actor TEXT NOT NULL,target TEXT NOT NULL DEFAULT '');

CREATE TABLE tentative_objects(object_ref TEXT NOT NULL,author TEXT NOT NULL,version INTEGER NOT NULL,created INTEGER NOT NULL, object_type TEXT NOT NULL DEFAULT 'Note' CHECK(object_type IN ('Note','Question')), question_evidence TEXT NOT NULL DEFAULT '',PRIMARY KEY(object_ref,author));

CREATE TABLE verified_objects(object_ref TEXT PRIMARY KEY,author TEXT NOT NULL);

CREATE TABLE verified_aliases(alias TEXT PRIMARY KEY,object_ref TEXT NOT NULL UNIQUE,author TEXT NOT NULL);

CREATE TABLE enqueue_retries(delivery_id TEXT PRIMARY KEY,generation INTEGER NOT NULL,attempts INTEGER NOT NULL,next_at INTEGER NOT NULL,error_class TEXT NOT NULL);

CREATE TABLE reference_versions(delivery_id TEXT NOT NULL,generation INTEGER NOT NULL,object_ref TEXT NOT NULL,author TEXT NOT NULL,recipient TEXT NOT NULL,version INTEGER NOT NULL,PRIMARY KEY(delivery_id,generation));

CREATE TABLE activity_fingerprints(activity_id TEXT PRIMARY KEY,digest TEXT NOT NULL);

CREATE TABLE object_quarantine(object_ref TEXT PRIMARY KEY,reason TEXT NOT NULL);

CREATE TABLE actor_deletions(actor TEXT PRIMARY KEY,activity_id TEXT NOT NULL,created INTEGER NOT NULL);

CREATE TABLE actor_deletion_recipients(actor TEXT NOT NULL,recipient TEXT NOT NULL,PRIMARY KEY(actor,recipient));

CREATE TABLE question_states(object_ref TEXT PRIMARY KEY,author TEXT NOT NULL,source_version INTEGER NOT NULL,shape TEXT NOT NULL,tallies TEXT NOT NULL,voters INTEGER NOT NULL,closed INTEGER NOT NULL,deadline TEXT NOT NULL,revision INTEGER NOT NULL);

CREATE TABLE question_attempts(delivery_id TEXT NOT NULL,generation INTEGER NOT NULL,object_ref TEXT NOT NULL,author TEXT NOT NULL,recipient TEXT NOT NULL,recipient_follow TEXT NOT NULL,revision INTEGER NOT NULL,author_activity INTEGER NOT NULL,attempted INTEGER NOT NULL,http_success INTEGER NOT NULL,PRIMARY KEY(delivery_id,generation));

CREATE TABLE activity_digests(activity_id TEXT PRIMARY KEY,digest TEXT NOT NULL);

CREATE TABLE actor_cancellations(
 id TEXT PRIMARY KEY,actor TEXT NOT NULL,follow_id TEXT NOT NULL,phase TEXT NOT NULL,cursor INTEGER NOT NULL DEFAULT 0,
 member_cursor TEXT NOT NULL DEFAULT '',max_message INTEGER NOT NULL,max_delivery INTEGER NOT NULL,max_source INTEGER NOT NULL,
 max_object INTEGER NOT NULL,max_tentative INTEGER NOT NULL,max_lifecycle INTEGER NOT NULL,max_activity INTEGER NOT NULL,
 notification_message TEXT NOT NULL DEFAULT '',event_id INTEGER NOT NULL DEFAULT 0,created INTEGER NOT NULL,touched INTEGER NOT NULL DEFAULT 0,completed INTEGER NOT NULL DEFAULT 0,cancelled INTEGER NOT NULL DEFAULT 0,retry_after INTEGER NOT NULL DEFAULT 0,failures INTEGER NOT NULL DEFAULT 0, expired_recipients INTEGER NOT NULL DEFAULT 0, expanded_recipients INTEGER NOT NULL DEFAULT 0, notification_pending INTEGER NOT NULL DEFAULT 0, notification_queued INTEGER NOT NULL DEFAULT 0, notification_sent INTEGER NOT NULL DEFAULT 0, notification_dead INTEGER NOT NULL DEFAULT 0, notification_cancelled INTEGER NOT NULL DEFAULT 0);

CREATE TABLE actor_cancellation_members(task_id TEXT NOT NULL REFERENCES actor_cancellations(id),actor TEXT NOT NULL,follow_id TEXT NOT NULL,inbox TEXT NOT NULL, notification_checked INTEGER NOT NULL DEFAULT 0,PRIMARY KEY(task_id,actor));

CREATE TABLE actor_notification_results(
 notification TEXT NOT NULL,actor TEXT NOT NULL,recipient TEXT NOT NULL,follow_id TEXT NOT NULL,inbox TEXT NOT NULL,
 delivery_id TEXT NOT NULL DEFAULT '',generation INTEGER NOT NULL DEFAULT 0,
 result TEXT NOT NULL CHECK(result IN ('unexpanded','unknown','not_targeted','pending','queued','sent','dead','cancelled','expired','ineligible')),
 audience INTEGER NOT NULL DEFAULT 1 CHECK(audience IN (0,1)),
 observed INTEGER NOT NULL,finalized INTEGER NOT NULL DEFAULT 0,
 PRIMARY KEY(notification,recipient,follow_id,inbox));

CREATE TABLE original_cleanup_due(message_id TEXT PRIMARY KEY,expires INTEGER NOT NULL);

CREATE TABLE membership_cancellations(
 event_id INTEGER PRIMARY KEY,actor TEXT NOT NULL,follow_id TEXT NOT NULL,
 phase TEXT NOT NULL,cursor INTEGER NOT NULL DEFAULT 0,recipient_cursor TEXT NOT NULL DEFAULT '',
 max_delivery INTEGER NOT NULL,max_message INTEGER NOT NULL,max_source INTEGER NOT NULL,
 touched INTEGER NOT NULL DEFAULT 0,completed INTEGER NOT NULL DEFAULT 0,retry_after INTEGER NOT NULL DEFAULT 0,failures INTEGER NOT NULL DEFAULT 0);

CREATE TABLE enqueue_reservations(
 delivery_id TEXT NOT NULL,generation INTEGER NOT NULL,token INTEGER NOT NULL,
 host TEXT NOT NULL,control INTEGER NOT NULL,state TEXT NOT NULL CHECK(state IN ('held','released')),
 reserved INTEGER NOT NULL,touched INTEGER NOT NULL,wait_kind TEXT NOT NULL DEFAULT '',
 PRIMARY KEY(delivery_id,generation));

CREATE TABLE "membership_events" (
 id INTEGER PRIMARY KEY,actor TEXT NOT NULL,follow_id TEXT NOT NULL,
 reason TEXT NOT NULL CHECK(reason IN ('inbox_gone','remote_unfollow','admin_suspend','remote_block','actor_deleted','allowed_hosts_removed','reverse_timeout','mutual_end','reverse_rejected')),
 created INTEGER NOT NULL,cancelled INTEGER NOT NULL);

CREATE INDEX deliveries_state_updated ON deliveries(state,updated,id);

CREATE INDEX messages_object_ref ON messages(object_ref);

CREATE INDEX delivery_events_finished ON delivery_events(finished);

CREATE INDEX deliveries_message ON deliveries(message_id);

CREATE INDEX delivery_events_recipient_finished ON delivery_events(recipient,finished);

CREATE INDEX receipts_created ON receipts(created);

CREATE INDEX activity_sources_object ON activity_sources(object_ref);

CREATE INDEX messages_source_activity ON messages(source_activity);

CREATE INDEX messages_object_sequence ON messages(object_ref,sequence);

CREATE INDEX messages_sequence ON messages(sequence);

CREATE INDEX activity_sources_member ON activity_sources(source_actor,source_follow);

CREATE INDEX delivery_versions_recipient ON delivery_versions(object_ref,author,recipient,version);

CREATE INDEX enqueue_retries_due ON enqueue_retries(next_at,delivery_id);

CREATE INDEX messages_enqueue_kind ON messages(kind,id);

CREATE INDEX reference_versions_recipient ON reference_versions(object_ref,author,recipient,version);

CREATE INDEX activity_sources_actor_kind ON activity_sources(actor,kind,object_ref);

CREATE INDEX objects_author_state ON objects(author,state,id);

CREATE INDEX verified_objects_author ON verified_objects(author,object_ref);

CREATE INDEX lifecycle_tombstones_actor ON lifecycle_tombstones(actor,target);

CREATE INDEX tentative_objects_author ON tentative_objects(author,created);

CREATE INDEX question_attempts_barrier ON question_attempts(object_ref,author,recipient,revision);

CREATE INDEX question_attempts_current ON question_attempts(object_ref,author,recipient,recipient_follow,revision);

CREATE INDEX deliveries_message_recipient ON deliveries(message_id,recipient);

CREATE INDEX members_state_actor ON members(state,actor);

CREATE INDEX activity_sources_author_kind ON activity_sources(author,kind,id);

CREATE INDEX actor_cancellations_actor ON actor_cancellations(actor,notification_message,completed);

CREATE INDEX actor_cancellations_touched ON actor_cancellations(touched);

CREATE INDEX actor_cancellations_progress ON actor_cancellations(completed,touched,id);

CREATE INDEX actor_cancellations_notification ON actor_cancellations(notification_message) WHERE notification_message<>'';

CREATE INDEX actor_notification_delivery ON actor_notification_results(delivery_id) WHERE delivery_id<>'';

CREATE INDEX messages_original_expiry ON messages(original_expires,id) WHERE mode='original' AND length(body)>0;

CREATE INDEX messages_original_due ON messages(original_expires,id) WHERE mode='original';

CREATE INDEX original_cleanup_expiry ON original_cleanup_due(expires,message_id);

CREATE INDEX membership_cancellation_progress ON membership_cancellations(completed,touched,event_id);

CREATE INDEX membership_cancellation_touched ON membership_cancellations(touched);

CREATE INDEX messages_member_enrollment ON messages(source_actor,source_follow);

CREATE INDEX deliveries_pending_recipient ON deliveries(recipient,recipient_follow) WHERE state IN ('pending','queued');

CREATE INDEX deliveries_pending_message ON deliveries(message_id) WHERE state IN ('pending','queued');

CREATE INDEX membership_events_actor ON membership_events(actor,id);

CREATE UNIQUE INDEX membership_events_gone ON membership_events(actor,follow_id) WHERE reason='inbox_gone';

CREATE TRIGGER delivery_terminal_event AFTER UPDATE OF state ON deliveries WHEN NEW.state IN ('sent','dead') AND OLD.state IN ('pending','queued') BEGIN
INSERT INTO delivery_events(delivery_id,generation,state,source_actor,source_follow,kind,finished,seconds,recipient,recipient_follow) SELECT NEW.id,NEW.generation,NEW.state,m.source_actor,m.source_follow,m.kind,NEW.updated,max(NEW.updated-NEW.created,0),NEW.recipient,NEW.recipient_follow FROM messages m WHERE m.id=NEW.message_id ON CONFLICT(delivery_id,generation) DO NOTHING;
END;

CREATE TRIGGER lifecycle_delivery_count AFTER UPDATE OF state ON deliveries WHEN NEW.state IN ('sent','dead') AND OLD.state IN ('pending','queued') BEGIN
 INSERT INTO lifecycle_delivery_counts SELECT kind,mode,NEW.state,1 FROM messages WHERE id=NEW.message_id AND kind IN ('Create','Announce','Update','Delete','Undo') ON CONFLICT(kind,mode,state) DO UPDATE SET value=value+1;
 END;

CREATE TRIGGER message_sequence AFTER INSERT ON messages BEGIN UPDATE messages SET sequence=(SELECT coalesce(max(sequence),0)+1 FROM messages) WHERE id=NEW.id; END;

CREATE TRIGGER actor_notification_insert AFTER INSERT ON deliveries BEGIN
UPDATE actor_cancellations SET expanded_recipients=expanded_recipients+1,notification_pending=notification_pending+(NEW.state='pending'),notification_queued=notification_queued+(NEW.state='queued'),notification_sent=notification_sent+(NEW.state='sent'),notification_dead=notification_dead+(NEW.state='dead'),notification_cancelled=notification_cancelled+(NEW.state='cancelled') WHERE notification_message=NEW.message_id AND notification_message<>'';
END;

CREATE TRIGGER actor_notification_state AFTER UPDATE OF state ON deliveries WHEN OLD.state<>NEW.state BEGIN
UPDATE actor_cancellations SET notification_pending=notification_pending+(NEW.state='pending')-(OLD.state='pending'),notification_queued=notification_queued+(NEW.state='queued')-(OLD.state='queued'),notification_sent=notification_sent+(NEW.state='sent')-(OLD.state='sent'),notification_dead=notification_dead+(NEW.state='dead')-(OLD.state='dead'),notification_cancelled=notification_cancelled+(NEW.state='cancelled')-(OLD.state='cancelled') WHERE notification_message=NEW.message_id AND notification_message<>'';
END;

CREATE TRIGGER original_cleanup_insert AFTER INSERT ON deliveries WHEN NEW.state IN ('pending','queued') BEGIN
 INSERT OR IGNORE INTO original_cleanup_due SELECT id,original_expires FROM messages WHERE id=NEW.message_id AND mode='original';
 END;

CREATE TRIGGER original_cleanup_state AFTER UPDATE OF state ON deliveries BEGIN
 INSERT OR IGNORE INTO original_cleanup_due SELECT id,original_expires FROM messages WHERE id=NEW.message_id AND mode='original' AND NEW.state IN ('pending','queued');
 DELETE FROM original_cleanup_due WHERE message_id=NEW.message_id AND NOT EXISTS(SELECT 1 FROM deliveries d WHERE d.message_id=NEW.message_id AND d.state IN ('pending','queued'));
 END;

CREATE TRIGGER original_cleanup_expiry_change AFTER UPDATE OF original_expires ON messages BEGIN
 UPDATE original_cleanup_due SET expires=NEW.original_expires WHERE message_id=NEW.id;
 END;

CREATE TRIGGER actor_notification_result_insert AFTER INSERT ON deliveries BEGIN
 INSERT INTO actor_notification_results(notification,actor,recipient,follow_id,inbox,delivery_id,generation,result,observed,finalized)
 SELECT m.id,x.actor,NEW.recipient,NEW.recipient_follow,NEW.inbox,NEW.id,NEW.generation,NEW.state,NEW.updated,
 CASE WHEN NEW.state IN ('sent','dead','cancelled') THEN NEW.updated ELSE 0 END
 FROM messages m JOIN activity_sources a ON a.id=m.source_activity JOIN actor_deletions x ON x.actor=a.actor
 WHERE m.id=NEW.message_id AND m.kind='Delete' AND m.mode='original' AND m.object_ref=x.actor AND a.kind='Delete' AND a.object_ref=x.actor
 ON CONFLICT(notification,recipient,follow_id,inbox) DO UPDATE SET delivery_id=excluded.delivery_id,generation=excluded.generation,result=excluded.result,audience=1,observed=excluded.observed,finalized=excluded.finalized WHERE actor_notification_results.delivery_id='';
 END;

CREATE TRIGGER actor_notification_result_state AFTER UPDATE OF state,generation ON deliveries
 WHEN OLD.state<>NEW.state OR OLD.generation<>NEW.generation BEGIN
 UPDATE actor_notification_results SET generation=NEW.generation,result=NEW.state,observed=NEW.updated,
 finalized=CASE WHEN NEW.state IN ('sent','dead','cancelled') THEN NEW.updated ELSE 0 END
 WHERE delivery_id=NEW.id AND notification=NEW.message_id AND recipient=NEW.recipient AND follow_id=NEW.recipient_follow AND inbox=NEW.inbox AND generation=OLD.generation;
 END;

CREATE TRIGGER enqueue_reservation_delivery AFTER UPDATE OF state,generation ON deliveries
WHEN NEW.state IN ('sent','dead','cancelled') OR OLD.generation<>NEW.generation BEGIN
 DELETE FROM enqueue_reservations WHERE delivery_id=OLD.id AND generation=OLD.generation; END;

CREATE TRIGGER enqueue_reservation_member AFTER UPDATE OF state,follow_id,inbox ON members
WHEN OLD.state<>NEW.state OR OLD.follow_id<>NEW.follow_id OR OLD.inbox<>NEW.inbox BEGIN
 UPDATE enqueue_reservations SET state='released',touched=unixepoch(),wait_kind='membership'
 WHERE state='held' AND EXISTS(SELECT 1 FROM deliveries d JOIN messages m ON m.id=d.message_id
 WHERE d.id=enqueue_reservations.delivery_id AND d.generation=enqueue_reservations.generation AND
 ((d.recipient=OLD.actor AND d.recipient_follow=OLD.follow_id) OR
 (m.source_actor=OLD.actor AND m.source_follow=OLD.follow_id AND m.kind IN ('Create','Update','Announce')))); END;

CREATE TRIGGER enqueue_reservation_actor AFTER INSERT ON actor_deletions BEGIN
 UPDATE enqueue_reservations SET state='released',touched=unixepoch(),wait_kind='actor_deleted'
 WHERE state='held' AND EXISTS(SELECT 1 FROM deliveries d JOIN messages m ON m.id=d.message_id
 LEFT JOIN activity_sources a ON a.id=m.source_activity
 WHERE d.id=enqueue_reservations.delivery_id AND d.generation=enqueue_reservations.generation
 AND (d.recipient=NEW.actor OR (m.kind IN ('Create','Update','Announce')
 AND (m.activity_author=NEW.actor OR a.actor=NEW.actor OR a.author=NEW.actor)))); END;

CREATE TRIGGER enqueue_reservation_source AFTER UPDATE OF state ON activity_sources
WHEN NEW.state NOT IN ('active','superseded') AND NEW.kind IN ('Create','Update','Announce') BEGIN
 UPDATE enqueue_reservations SET state='released',touched=unixepoch(),wait_kind='withdrawn'
 WHERE state='held' AND (delivery_id,generation) IN
 (SELECT d.id,d.generation FROM messages m JOIN deliveries d ON d.message_id=m.id WHERE m.source_activity=NEW.id); END;

CREATE TRIGGER actor_cancellation_count AFTER UPDATE OF state ON deliveries
 WHEN NEW.state='cancelled' AND OLD.state IN ('pending','queued') BEGIN
 UPDATE membership_events SET cancelled=cancelled+1 WHERE id IN
 (SELECT c.event_id FROM actor_cancellations c JOIN messages m ON m.id=NEW.message_id
 WHERE c.event_id<>0 AND c.notification_message='' AND c.completed=0 AND c.actor IN (NEW.recipient,m.source_actor)
 AND NEW.rowid<=c.max_delivery AND m.rowid<=c.max_message AND c.follow_id<>'' AND
 (NEW.recipient=c.actor AND NEW.recipient_follow=c.follow_id OR m.kind IN ('Create','Update','Announce') AND m.source_actor=c.actor AND m.source_follow=c.follow_id));
 UPDATE actor_cancellations SET cancelled=cancelled+1 WHERE notification_message='' AND completed=0 AND NEW.rowid<=max_delivery
 AND actor IN (NEW.recipient,(SELECT source_actor FROM messages WHERE id=NEW.message_id),
 (SELECT activity_author FROM messages WHERE id=NEW.message_id),
 (SELECT a.actor FROM activity_sources a JOIN messages m ON m.source_activity=a.id WHERE m.id=NEW.message_id),
 (SELECT v.author FROM verified_objects v JOIN messages m ON m.object_ref=v.object_ref WHERE m.id=NEW.message_id)) AND EXISTS(
 SELECT 1 FROM messages m WHERE m.id=NEW.message_id AND m.rowid<=actor_cancellations.max_message AND (
 (NEW.recipient=actor_cancellations.actor AND NEW.recipient_follow=actor_cancellations.follow_id AND actor_cancellations.follow_id<>'') OR
 (m.kind IN ('Create','Update','Announce') AND (
 (m.source_actor=actor_cancellations.actor AND m.source_follow=actor_cancellations.follow_id AND actor_cancellations.follow_id<>'') OR
 EXISTS(SELECT 1 FROM activity_sources a WHERE a.id=m.source_activity AND a.actor=actor_cancellations.actor) OR
 EXISTS(SELECT 1 FROM objects o JOIN verified_objects v ON v.object_ref=o.id AND v.author=o.author WHERE o.id=m.object_ref AND v.author=actor_cancellations.actor AND NOT EXISTS(SELECT 1 FROM object_quarantine q WHERE q.object_ref=o.id))))));
 END;

CREATE TRIGGER membership_cancellation_count AFTER UPDATE OF state ON deliveries
 WHEN NEW.state='cancelled' AND OLD.state IN ('pending','queued') BEGIN
 UPDATE membership_events SET cancelled=cancelled+1 WHERE id IN
 (SELECT c.event_id FROM membership_cancellations c WHERE c.completed=0 AND NEW.rowid<=c.max_delivery AND
 ((NEW.recipient=c.actor AND NEW.recipient_follow=c.follow_id) OR EXISTS(SELECT 1 FROM messages m WHERE m.id=NEW.message_id AND m.rowid<=c.max_message AND m.source_actor=c.actor AND m.source_follow=c.follow_id AND m.kind IN ('Create','Update','Announce')))); END;

CREATE TABLE peer_contracts(follow_id TEXT PRIMARY KEY REFERENCES follow_history(id),host TEXT NOT NULL,actor TEXT NOT NULL,inbox TEXT NOT NULL,mode TEXT NOT NULL CHECK(mode IN ('mutual_account','mutual_server')),target TEXT NOT NULL);

CREATE INDEX peer_host ON peer_contracts(host);

CREATE TABLE reverse_follows(
 id TEXT PRIMARY KEY, follow_id TEXT NOT NULL UNIQUE REFERENCES peer_contracts(follow_id),
 phase TEXT NOT NULL CHECK(phase IN ('waiting_accept','ready','awaiting','accepted','closing','closed')),
 follow_delivery_id TEXT NOT NULL UNIQUE, undo_delivery_id TEXT NOT NULL UNIQUE,
 first_attempt_at INTEGER NOT NULL DEFAULT 0, deadline INTEGER NOT NULL DEFAULT 0,
 closed_reason TEXT NOT NULL DEFAULT '', updated INTEGER NOT NULL);

CREATE INDEX reverse_deadline ON reverse_follows(phase,deadline,id);

CREATE TABLE reverse_responses(id TEXT PRIMARY KEY,reverse_id TEXT NOT NULL REFERENCES reverse_follows(id),actor TEXT NOT NULL,kind TEXT NOT NULL CHECK(kind IN ('Accept','Reject','UndoAccept')),reference TEXT NOT NULL,UNIQUE(reverse_id,kind));

CREATE TRIGGER reverse_delivery_result AFTER UPDATE OF state ON deliveries
WHEN NEW.state='sent' OR (NEW.state='dead' AND NEW.last_error='HTTP 410')
BEGIN
 UPDATE reverse_follows SET phase='ready',updated=NEW.updated
 WHERE follow_id=NEW.recipient_follow AND phase='waiting_accept' AND NEW.state='sent'
 AND EXISTS(SELECT 1 FROM members r WHERE r.actor=NEW.recipient AND r.follow_id=NEW.recipient_follow AND r.inbox=NEW.inbox AND r.state='approved' AND r.accept_delivery_id=NEW.id);
 UPDATE reverse_follows SET phase='closed',updated=NEW.updated WHERE undo_delivery_id=NEW.id AND phase='closing';
END;
