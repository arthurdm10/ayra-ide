package headless

import (
	"context"
	"slices"
	"time"

	"github.com/arthurdm10/ayra-ide/internal/app"
)

const (
	pollEvery = 50 * time.Millisecond
	// quietFor is how long the console must stay unchanged to count as drained.
	quietFor = 100 * time.Millisecond
)

// waitFor returns the first snapshot satisfying cond, checking on every
// controller signal and at least every pollEvery. On timeout it returns the
// latest snapshot with ctx's error.
func (s session) waitFor(ctx context.Context, cond func(app.StateSnapshot) bool) (app.StateSnapshot, error) {
	tick := time.NewTicker(pollEvery)
	defer tick.Stop()
	for {
		snap := s.ctrl.Snapshot()
		if cond(snap) {
			return snap, nil
		}
		select {
		case <-ctx.Done():
			return snap, ctx.Err()
		case <-s.wake:
		case <-tick.C:
		}
	}
}

// settle waits for the program's terminal output to stop arriving: it is read
// by another goroutine and can trail the stop that follows it.
func (s session) settle(ctx context.Context) {
	logs := s.ctrl.Snapshot().Logs
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(quietFor):
		}
		next := s.ctrl.Snapshot().Logs
		if slices.Equal(logs, next) {
			return
		}
		logs = next
	}
}
