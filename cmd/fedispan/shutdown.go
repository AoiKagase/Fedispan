package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"
)

type httpStopper interface {
	Shutdown(context.Context) error
	Close() error
}
type workerStopper interface {
	Drain(context.Context) error
	Stop(context.Context) error
}
type stopBudgets struct{ http, background, drain, stop time.Duration }

// 58 seconds leaves seven seconds for close/finalization under systemd's 65s.
var defaultStopBudgets = stopBudgets{15 * time.Second, 10 * time.Second, 25 * time.Second, 8 * time.Second}

func stopRelay(server httpStopper, worker workerStopper, cancel context.CancelFunc, done []<-chan struct{}, budgets stopBudgets) error {
	var failures []error
	stage := func(name string, budget time.Duration, f func(context.Context) error) {
		ctx, end := context.WithTimeout(context.Background(), budget)
		defer end()
		if err := f(ctx); err != nil {
			// Stages and error categories only; underlying errors may contain URLs.
			slog.Warn("relay shutdown stage failed", "stage", name)
			failures = append(failures, fmt.Errorf("%s shutdown failed", name))
		}
	}
	stage("http", budgets.http, func(ctx context.Context) error {
		if err := server.Shutdown(ctx); err != nil {
			return errors.Join(err, server.Close())
		}
		return nil
	})
	cancel()
	stage("background", budgets.background, func(ctx context.Context) error {
		for _, ch := range done {
			select {
			case <-ch:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		return nil
	})
	stage("drain", budgets.drain, worker.Drain)
	stage("stop", budgets.stop, worker.Stop)
	return errors.Join(failures...)
}
