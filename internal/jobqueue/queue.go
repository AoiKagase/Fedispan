// Package jobqueue defines the application-facing bulk enqueue contract.
package jobqueue

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

var ErrStoredIdentity = errors.New("stored queue job identity mismatch")

// Job contains only a durable delivery reference, not an ActivityPub payload.
// Generation changes only when an operator explicitly retries a terminal job.
type Job struct {
	DeliveryID string `json:"delivery_id"`
	Generation int    `json:"generation"`
}

// UnmarshalJSON rejects missing fields before a saved queue payload can be
// mistaken for the valid generation zero. It accepts unknown future fields.
func (j *Job) UnmarshalJSON(data []byte) error {
	var saved struct {
		DeliveryID *string `json:"delivery_id"`
		Generation *int    `json:"generation"`
	}
	if err := json.Unmarshal(data, &saved); err != nil {
		return err
	}
	if saved.DeliveryID == nil || *saved.DeliveryID == "" || saved.Generation == nil || *saved.Generation < 0 {
		return ErrStoredIdentity
	}
	j.DeliveryID, j.Generation = *saved.DeliveryID, *saved.Generation
	return nil
}

func (j Job) ID() string { return fmt.Sprintf("%s-%d", j.DeliveryID, j.Generation) }

type Result struct {
	Job Job
	Err error
}

// Producer returns exactly one result per input, in input order. An error is
// ambiguous (the server may have committed); re-enqueue with the same Job.ID.
// Implementations must not promise all-or-nothing batch semantics.
type Producer interface {
	EnqueueBatch(context.Context, []Job) []Result
}

type Status int

const (
	Missing Status = iota
	Pending
	Completed
	Failed
)

type Inspector interface {
	Inspect(context.Context, Job) (Status, error)
}

type Outcome struct {
	Err        error
	Permanent  bool
	Delay      time.Duration
	RetryAfter time.Duration
}
type Handler func(context.Context, Job) Outcome

// Sequential is the v1.6.0 fallback. Stop after an error to avoid hammering
// an unavailable Redis; leave every unsent item explicitly marked as failed.
func Sequential(ctx context.Context, jobs []Job, add func(context.Context, Job) error) []Result {
	results := make([]Result, len(jobs))
	var prior error
	for i, j := range jobs {
		results[i].Job = j
		if prior != nil {
			results[i].Err = fmt.Errorf("batch not attempted: %w", prior)
			continue
		}
		if err := ctx.Err(); err != nil {
			prior = err
			results[i].Err = err
			continue
		}
		if err := add(ctx, j); err != nil {
			prior = err
			results[i].Err = err
		}
	}
	return results
}
