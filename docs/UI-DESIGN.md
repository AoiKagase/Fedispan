# FediSpan WebUI設計

公開/管理テンプレートは実装済みです。この文書と`ui-preview.html`は合成データによる設計資料であり、実運用・ブラウザ実画面の検証結果ではありません。現行の管理監視cacheと通知会計は[IMPLEMENTATION](IMPLEMENTATION.md)、検証範囲は[VALIDATION](VALIDATION.md)を参照してください。

## Direction

Dark navy and teal, Japanese interface, Go html/template + embed, local assets only. Two surfaces: public status and authenticated administration. The public page leads with a relay-wide delivery line chart, followed by a participant list with compact per-source line charts on the right, then participation instructions. No promotional headline or topology diagram. The accompanying HTML is a disposable visual proposal using synthetic data and reserved domains, not a live deployment.

## Public status

- FediSpan identity, tagline, overall state and observation timestamp. Stale or unavailable data must never appear healthy.
- Each participant row shows the server domain, its completed delivery count and a right-aligned line chart covering 24 hours. Received means that server to FediSpan (accepted activities); delivered means FediSpan to that server (HTTP success and SQLite completion). All row charts use the same vertical scale. Provide accessible numerical values. Delivery errors belong to the destination row, never to the originating server's row.
- Latest refinement: the main chart switches delivery outcomes, accepted input, sampled backlog and mean completion latency. Never mix seconds and counts on one axis or replace missing samples with zero. Row charts have two lines (received and delivered); the 24-hour column displays “エラー” when a terminal failure exists in that window.
- Keep the participant list in a bounded-height scrolling region with sticky column headings and keyboard focus. It is an in-page region, not a separate browsing context. Remove the long explanatory paragraph and visible numeric expanders from the public view; retain short period/unit labels and screen-reader data tables. Detailed inspection belongs in administration.
- Reference inspection of the prior UI confirmed the useful metadata: display name, public domain link, software name/version, and registration availability. Show registration restrictions separately from relay participation. Metadata is self-reported; an unavailable value is unknown, never inferred from a failed fetch.
- Add a server icon before its display name, with an initial-letter fallback. Production icon retrieval must use the existing SSRF-protected HTTP client, bounded image decoding, raster-only transcoding, and a local cache/proxy. Browsers must not make direct requests to participant image hosts.
- No topology, post-level communication relationships or destination breakdown. Mobile retains the server/chart row relationship in a scrollable table.
- Public participant list: domain, participation status and public origin link. Only approved members who agreed to listing appear; default is unlisted. Enrollment discloses this choice; members may request removal.
- Invitation-only policy and administrator login. No actor/inbox URLs, job IDs, private failure details, messages, credentials or infrastructure details.
- Participation instructions below the list show this relay's own inbox URL and account handle, with copy buttons. Generate them from the configured base URL; do not expose remote inbox URLs. Distinguish relay-URL and account input modes and state that invitation and administrator approval are required.

## Administration

- Overview: actionable faults first, pending/queued/dead totals, oldest outstanding age and dependency readiness.
- Deliveries: bounded state-filtered list, generation and safe failure category. Retry only dead deliveries, with a confirmation describing duplicate delivery and generation change.
- Participants: approve/reject, suspend/opt-out, separately recorded public-listing consent. Listing removal does not suspend delivery.
- Recovery: verification results and stopped-service CLI guidance. No restore button or private-key download endpoint.
- Single administrator authenticated using an externally supplied Argon2id hash, expiring opaque sessions, Secure/HttpOnly/SameSite cookies and CSRF protection. Unconfigured authentication disables administration.

## Layout and states

Desktop: narrow private navigation, wide tables, public graph with a compact statistics sidebar. Mobile: stacked navigation, responsive diagrams and scrollable tables. Keyboard focus and 44px controls; status uses words as well as color. Loading, first-run, empty, stale, degraded, denied and failure states are distinct. Tables supply an alternative to charts. The visual proposal is for review before production UI integration.
