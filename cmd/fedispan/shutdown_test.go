package main

import (
	"context"
	"errors"
	"testing"
	"time"
)

type fakeShutdown struct {
	seen  []time.Duration
	close bool
	fail  bool
}

func (f *fakeShutdown) record(ctx context.Context) error {
	d, ok := ctx.Deadline()
	if !ok {
		return errors.New("missing deadline")
	}
	f.seen = append(f.seen, time.Until(d))
	if f.fail {
		return errors.New("synthetic failure")
	}
	return nil
}
func (f *fakeShutdown) Shutdown(ctx context.Context) error { return f.record(ctx) }
func (f *fakeShutdown) Drain(ctx context.Context) error    { return f.record(ctx) }
func (f *fakeShutdown) Stop(ctx context.Context) error     { return f.record(ctx) }
func (f *fakeShutdown) Close() error                       { f.close = true; return nil }

func TestShutdownIndependentBudgetsAndErrors(t *testing.T) {
	f := &fakeShutdown{fail: true}
	blocked := make(chan struct{})
	cancelled := false
	b := stopBudgets{time.Second, time.Millisecond, 2 * time.Second, 3 * time.Second}
	err := stopRelay(f, f, func() { cancelled = true }, []<-chan struct{}{blocked}, b)
	if err == nil || !cancelled || !f.close || len(f.seen) != 3 {
		t.Fatal("failed stage concealed or later stage omitted", err)
	}
	for i, want := range []time.Duration{b.http, b.drain, b.stop} {
		if f.seen[i] <= want/2 || f.seen[i] > want {
			t.Fatal("shared or missing budget", f.seen)
		}
	}
	f = &fakeShutdown{}
	done := make(chan struct{})
	close(done)
	if err := stopRelay(f, f, func() {}, []<-chan struct{}{done}, b); err != nil {
		t.Fatal(err)
	}
	if sum := defaultStopBudgets.http + defaultStopBudgets.background + defaultStopBudgets.drain + defaultStopBudgets.stop; sum >= 65*time.Second {
		t.Fatal("stop budget exceeds service allowance")
	}
}
