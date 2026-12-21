package debug

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// MaxHardwareWatchpoints is the x86-64 architectural count of hardware debug
// registers (DR0–DR3).
const MaxHardwareWatchpoints = 4

// wrapWatchExpr validates spec and wraps bare symbols, hex addresses, or
// register expressions in an explicit C width cast so GDB accepts untyped
// assembly symbols for hardware watchpoints.
func wrapWatchExpr(spec WatchpointSpec) (string, error) {
	raw := spec.Expr
	if strings.ContainsAny(raw, "\x00\r\n\";'`") {
		return "", errors.New("watchpoint expression contains unsupported character")
	}
	expr := strings.TrimSpace(raw)
	if expr == "" {
		return "", errors.New("watchpoint expression is empty")
	}
	var cType string
	switch spec.Width {
	case 1:
		cType = "unsigned char"
	case 2:
		cType = "unsigned short"
	case 4:
		cType = "unsigned int"
	case 8:
		cType = "unsigned long"
	default:
		return "", fmt.Errorf("invalid watchpoint width %d (want 1, 2, 4, or 8)", spec.Width)
	}
	if strings.HasPrefix(expr, "*(") {
		return expr, nil
	}
	low := strings.ToLower(expr)
	if strings.HasPrefix(low, "0x") || strings.HasPrefix(expr, "$") {
		return fmt.Sprintf("*(%s*)(%s)", cType, expr), nil
	}
	return fmt.Sprintf("*(%s*)&(%s)", cType, expr), nil
}

// watchInsertCmd builds the GDB/MI3 command for inserting a watchpoint.
// Expressions containing spaces (such as `unsigned long`) must be MI-quoted
// or GDB rejects them with "Garbage following <expression>".
func watchInsertCmd(spec WatchpointSpec, wrapped string) string {
	arg := wrapped
	if strings.ContainsAny(wrapped, " \t") {
		arg = miQuote(wrapped)
	}
	switch spec.Kind {
	case WatchRead:
		return "-break-watch -r " + arg
	case WatchAccess:
		return "-break-watch -a " + arg
	default:
		return "-break-watch " + arg
	}
}

// isWatchpointLimitMsg reports whether a GDB log stream line indicates the
// x86-64 hardware debug registers (DR0–DR3) are exhausted.
func isWatchpointLimitMsg(msg string) bool {
	low := strings.ToLower(msg)
	return strings.Contains(low, "could not insert hardware watchpoint") ||
		strings.Contains(low, "too many hardware breakpoints/watchpoints")
}

func watchpointLimitError(used int) error {
	return fmt.Errorf("%w (%d/%d x86-64 debug registers in use); remove a watchpoint before adding another", ErrWatchpointLimit, used, MaxHardwareWatchpoints)
}

// AddWatchpoint wraps spec.Expr in a typed width cast and inserts a hardware
// watchpoint on the active session. Refuses a 5th watchpoint proactively with
// ErrWatchpointLimit.
func (e *GDBEngine) AddWatchpoint(spec WatchpointSpec) (Watchpoint, error) {
	wrapped, err := wrapWatchExpr(spec)
	if err != nil {
		return Watchpoint{}, err
	}
	s := e.currentSession()
	if s == nil || s.ended.Load() {
		return Watchpoint{}, ErrNotActive
	}
	s.bpMu.Lock()
	defer s.bpMu.Unlock()
	if len(s.watchpoints) >= MaxHardwareWatchpoints {
		return Watchpoint{}, watchpointLimitError(len(s.watchpoints))
	}
	ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
	rec, err := s.conn.command(ctx, watchInsertCmd(spec, wrapped))
	cancel()
	if err != nil {
		if isWatchpointLimitMsg(err.Error()) {
			return Watchpoint{}, watchpointLimitError(len(s.watchpoints))
		}
		return Watchpoint{}, fmt.Errorf("add watchpoint %q: %w", spec.Expr, err)
	}
	num := extractField(rec.Line, "number")
	s.nextWatchID++
	wp := Watchpoint{
		ID:      s.nextWatchID,
		Spec:    spec,
		Wrapped: wrapped,
		GDBNum:  num,
	}
	s.watchpoints = append(s.watchpoints, wp)
	return wp, nil
}

// RemoveWatchpoint deletes the watchpoint identified by id from GDB and the
// active session.
func (e *GDBEngine) RemoveWatchpoint(id int) error {
	s := e.currentSession()
	if s == nil || s.ended.Load() {
		return ErrNotActive
	}
	s.bpMu.Lock()
	defer s.bpMu.Unlock()
	idx := slices.IndexFunc(s.watchpoints, func(w Watchpoint) bool { return w.ID == id })
	if idx < 0 {
		return fmt.Errorf("watchpoint %d not found", id)
	}
	wp := s.watchpoints[idx]
	if wp.GDBNum != "" {
		ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
		_, err := s.conn.command(ctx, "-break-delete "+wp.GDBNum)
		cancel()
		if err != nil {
			return fmt.Errorf("remove watchpoint %d: %w", id, err)
		}
	}
	s.watchpoints = slices.Delete(s.watchpoints, idx, idx+1)
	return nil
}

// Watchpoints returns a copy of the active session's watchpoints.
func (e *GDBEngine) Watchpoints() []Watchpoint {
	s := e.currentSession()
	if s == nil || s.ended.Load() {
		return nil
	}
	s.bpMu.Lock()
	defer s.bpMu.Unlock()
	return slices.Clone(s.watchpoints)
}
