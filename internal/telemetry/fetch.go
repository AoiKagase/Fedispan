package telemetry

import "sync/atomic"

// Fixed counters deliberately contain no destination labels.
var FetchRequests, FetchLimited, FetchFailures atomic.Uint64
