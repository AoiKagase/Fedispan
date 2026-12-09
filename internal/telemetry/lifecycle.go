package telemetry

import "sync/atomic"

// Fixed outcome counters contain no activity IDs, peer identities or bodies.
// They are process-local; committed lifecycle/delivery counts live in SQLite.
var OriginalVerified atomic.Uint64
var OriginalInvalid atomic.Uint64
var OriginalUnsupported atomic.Uint64
var LifecycleLoop atomic.Uint64
var FetchTemporary atomic.Uint64
var FetchPermanent atomic.Uint64
var NormalizationLimited atomic.Uint64
