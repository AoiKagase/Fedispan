# Changelog

## Unreleased

SQLite v14 adds actor-scoped account deletion and permanent publication barriers,
legacy ownership quarantine and a read-only ownership audit. Tombstones precede
stale Create admission; private Update cancellation ignores ancillary type errors
while retaining strict identity and audience parsing. Outbox result persistence
uses bounded independent deadlines, drains bounded batches, reserves ordinary
delivery capacity and continues reconciliation past individual failures.
Admission and bounded cleanup cover tentative metadata and unknown control
claims. Bulk cancellation avoids per-source SQL loops for membership removal.
See docs/REVIEW5-REPORT.md for current validation and remaining release gates.

SQLite v12 adds durable Follow identity history, bounded tentative ownership,
verified canonical metadata, Announce observation barriers and enqueue backoff.
Inbox control handling, stored queue identity validation and storage admission
checks are hardened. See docs/REVIEW4-REPORT.md for tests and limitations.

Release remains blocked by legacy poisoned ownership repair and outstanding
interoperability, FreeBSD operation and long-running validation gates.
