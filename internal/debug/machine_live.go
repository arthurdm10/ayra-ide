package debug

import (
	"context"
	"strings"
	"time"
)

// editRetry is how long changeStops waits for an interrupt to work before it
// sends another. One that comes too late is ignored, see runMachine.
const editRetry = 10 * time.Millisecond

// liveEdit is a change of breakpoints or watchpoints for the engine loop to make
// between two resumes.
type liveEdit struct {
	run  func()
	done chan struct{}
}

// changeStops runs change, which sets or deletes breakpoints or watchpoints.
// QEMU's connection takes no such change while the machine runs, which for an
// operating system is nearly always. So while the machine runs freely it is
// interrupted, and runMachine makes the change and resumes it, without a stop
// that the user sees.
func (s *gdbSession) changeStops(change func() error) (err error) {
	c := s.counted.Load()
	if c == nil || c.edits == nil {
		return change()
	}
	// Next starts as a step, and a step is over soon unless it waits at a hlt.
	for end := time.Now().Add(interruptGrace); !c.live.Load(); {
		select {
		case <-c.done:
			return change()
		case <-time.After(editRetry):
		}
		if time.Now().After(end) {
			return change() // GDB refuses it, and the next stop brings it back
		}
	}
	edit := liveEdit{run: func() { err = change() }, done: make(chan struct{})}
	for end := time.Now().Add(commandTimeout); ; {
		if time.Now().After(end) {
			return change() // QEMU hangs, and GDB refuses it
		}
		ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
		_, intErr := s.conn.command(ctx, "-exec-interrupt")
		cancel()
		if intErr != nil {
			return change()
		}
		select {
		case c.edits <- edit:
			<-edit.done
			return err
		case <-c.done:
			return change()
		case <-s.dead:
			return ErrNotActive
		case <-time.After(editRetry): // it can get lost, as in Interrupt
		}
	}
}

// makeEdits makes the changes that are waiting. After an interrupt that nobody
// else has asked for, it waits a moment for the change that did.
func (c *countedStep) makeEdits(interrupted bool) {
	wait := time.Duration(0)
	if interrupted {
		wait = interruptGrace / 4
	}
	for {
		select {
		case edit := <-c.edits:
			edit.run()
			close(edit.done)
			wait = 0
			continue
		default:
		}
		if wait == 0 {
			return
		}
		select {
		case edit := <-c.edits:
			edit.run()
			close(edit.done)
		case <-time.After(wait):
		}
		wait = 0
	}
}

// isSignalNotice reports whether text begins what GDB says about a signal.
func isSignalNotice(text string) bool {
	return strings.HasPrefix(text, "\nProgram") || strings.HasPrefix(text, "\nThread ")
}
