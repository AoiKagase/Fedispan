package relay

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"example.com/fedispan/internal/store"
	"example.com/fedispan/internal/telemetry"
)

// Diagnostics and mandatory retention have separate cancellation budgets.
func retentionCycle(ctx context.Context, s *store.Store, terminalDays, receiptDays int) error {
	expiry, expiryCancel := context.WithTimeout(ctx, 2*time.Second)
	startExpiry := time.Now()
	var expiryErr error
	for n := 0; n < 8 && time.Since(startExpiry) < 250*time.Millisecond; n++ {
		more, err := s.CleanupExpiredDeliveriesBatch(expiry, time.Now(), 1000)
		if err != nil {
			expiryErr = err
			break
		}
		if !more {
			break
		}
	}
	expiryCancel()
	start := time.Now()
	sample, cancel := context.WithTimeout(ctx, 2*time.Second)
	sampleErr := s.SampleQueue(sample, time.Now())
	cancel()
	telemetry.ObserveMaintenance(telemetry.MaintenanceSampling, time.Since(start), sampleErr)
	start = time.Now()
	cleanup, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	err := s.Cleanup(cleanup, time.Now(), terminalDays, receiptDays, 1000)
	telemetry.ObserveMaintenance(telemetry.MaintenanceRetention, time.Since(start), err)
	return errors.Join(expiryErr, sampleErr, err)
}

func localMaintenanceCycle(ctx context.Context, s *store.Store) error {
	capacityCtx, capacityCancel := context.WithTimeout(ctx, 2*time.Second)
	capacityErr := s.RecountCapacity(capacityCtx)
	capacityCancel()
	c, cancel := context.WithTimeout(ctx, 2*time.Second)
	start := time.Now()
	var first error = capacityErr
	for n := 0; n < 8 && time.Since(start) < 250*time.Millisecond; n++ {
		ready, err := s.ActorCancellationReady(c)
		if err != nil {
			first = errors.Join(first, err)
			break
		}
		if !ready {
			break
		}
		if err := s.AdvanceActorDeletions(c, 128); err != nil {
			first = errors.Join(first, err)
			break
		}
	}
	telemetry.ObserveMaintenance(telemetry.MaintenanceActor, time.Since(start), first)
	cancel()
	c, cancel = context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	start = time.Now()
	var membershipErr error
	for n := 0; n < 8 && time.Since(start) < 250*time.Millisecond; n++ {
		ready, err := s.MembershipCancellationReady(c)
		if err != nil {
			membershipErr = err
			first = errors.Join(first, err)
			break
		}
		if !ready {
			break
		}
		if err := s.AdvanceMembershipCancellations(c); err != nil {
			membershipErr = err
			first = errors.Join(first, err)
			break
		}
	}
	telemetry.ObserveMaintenance(telemetry.MaintenanceMembership, time.Since(start), membershipErr)
	cancel()
	c, cancel = context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	start = time.Now()
	var expiryErr error
	defer func() { telemetry.ObserveMaintenance(telemetry.MaintenanceExpiry, time.Since(start), expiryErr) }()
	// A failed actor task must not suppress expiry work.
	for n := 0; n < 8 && time.Since(start) < 250*time.Millisecond; n++ {
		more, err := s.CleanupOriginalsBatch(c, time.Now())
		if err != nil {
			expiryErr = err
			return errors.Join(first, err)
		}
		if !more {
			break
		}
	}
	return first
}

// RunMaintenance has no Redis or HTTP dependency. One goroutine owns all
// periodic local maintenance; each transaction stays on the existing single
// SQLite connection. Persistent actor cursors and expiry triggers resume work.
func RunMaintenance(ctx context.Context, s *store.Store, terminalDays, receiptDays int) {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	retention := time.NewTicker(time.Minute)
	defer retention.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			if err := localMaintenanceCycle(ctx, s); err != nil && ctx.Err() == nil {
				slog.Warn("local maintenance deferred")
			}
		case <-retention.C:
			if err := retentionCycle(ctx, s, terminalDays, receiptDays); err != nil && ctx.Err() == nil {
				slog.Warn("retention maintenance deferred")
			}
		}
	}
}
