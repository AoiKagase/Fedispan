# Changelog

## Unreleased

SQLite v12 adds durable Follow identity history, bounded tentative ownership,
verified canonical metadata, Announce observation barriers and enqueue backoff.
Inbox control handling, stored queue identity validation and storage admission
checks are hardened. See docs/REVIEW4-REPORT.md for tests and limitations.

Release remains blocked by legacy poisoned ownership repair and outstanding
interoperability, FreeBSD operation and long-running validation gates.
