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

// wrapWatchExpr validates spec and wraps bare symbols and hex addresses in an
// explicit C width cast so GDB accepts untyped assembly symbols for hardware
// watchpoints. Expressions that reference registers or convenience variables
// ($...) are rejected: GDB re-evaluates them on every step, so it falls back to
// a software watchpoint that single-steps the inferior.
func wrapWatchExpr(spec WatchpointSpec) (string, error) {
	raw := spec.Expr
	if strings.ContainsAny(raw, "\x00\r\n\";'`") {
		return "", errors.New("watchpoint expression contains unsupported character")
	}
	expr := strings.TrimSpace(raw)
	if expr == "" {
		return "", errors.New("watchpoint expression is empty")
	}
	if strings.Contains(expr, "$") {
		return "", errors.New("watchpoint expression cannot use registers or $variables (they force a slow software watchpoint); watch a symbol or a 0x address, e.g. the value of the register")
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
	if strings.HasPrefix(low, "0x") {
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
func (e *GDBEngine) AddWatchpoint(spec WatchpointSpec) (wp Watchpoint, err error) {
	s := e.currentSession()
	if s == nil {
		return Watchpoint{}, ErrNotActive
	}
	err = s.changeStops(func() (err error) {
		wp, err = s.addWatchpoint(spec)
		return err
	})
	return wp, err
}

func (s *gdbSession) addWatchpoint(spec WatchpointSpec) (Watchpoint, error) {
	guard := spec.Guard != StackGuard{}
	if guard {
		spec.Expr, spec.Width, spec.Kind = fmt.Sprintf("0x%x", spec.Guard.Slot), 8, WatchWrite
	}
	wrapped, err := wrapWatchExpr(spec)
	if err != nil {
		return Watchpoint{}, err
	}
	if s.ended.Load() {
		return Watchpoint{}, ErrNotActive
	}
	s.lockBPs()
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
	if num != "" && !isHardwareWatchpoint(s, num) {
		// GDB degraded to a software watchpoint: it would single-step the
		// inferior and bypass the DR0-DR3 accounting, so undo it.
		_ = s.deleteWatchpoint(num)
		return Watchpoint{}, fmt.Errorf("add watchpoint %q: GDB cannot use a hardware watchpoint for this expression", spec.Expr)
	}
	if guard {
		ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
		_, err := s.conn.command(ctx, "-break-condition "+num+" "+spec.Guard.condition())
		cancel()
		if err != nil {
			_ = s.deleteWatchpoint(num)
			return Watchpoint{}, fmt.Errorf("guard %s of %s: %w", spec.Guard.What, spec.Guard.Func, err)
		}
	}
	s.nextWatchID++
	wp := Watchpoint{
		ID:      s.nextWatchID,
		Spec:    spec,
		Wrapped: wrapped,
		GDBNum:  num,
	}
	ctx, cancel = context.WithTimeout(context.Background(), commandTimeout)
	defer cancel()
	s.lookAtGuard(ctx, &wp)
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
	return s.changeStops(func() error { return s.removeWatchpoint(id) })
}

func (s *gdbSession) removeWatchpoint(id int) error {
	s.lockBPs()
	defer s.bpMu.Unlock()
	idx := slices.IndexFunc(s.watchpoints, func(w Watchpoint) bool { return w.ID == id })
	if idx < 0 {
		return fmt.Errorf("watchpoint %d not found", id)
	}
	if err := s.deleteWatchpoint(s.watchpoints[idx].GDBNum); err != nil {
		return fmt.Errorf("remove watchpoint %d: %w", id, err)
	}
	s.watchpoints = slices.Delete(s.watchpoints, idx, idx+1)
	return nil
}

// deleteWatchpoint deletes the watchpoint that GDB knows as num, if it gave one.
func (s *gdbSession) deleteWatchpoint(num string) error {
	if num == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
	defer cancel()
	_, err := s.conn.command(ctx, "-break-delete "+num)
	return err
}

// fitWatchpoints makes the write watchpoints software ones while GDB before 15
// records, and hardware ones again afterwards: in a recording those versions miss
// the hardware ones, either way. Recording steps every instruction as it is, so
// software ones cost little there. Call it before the program resumes; a failure
// leaves the watchpoints as they were.
func (s *gdbSession) fitWatchpoints() {
	ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
	defer cancel()
	recording := s.currentRecordStatus().Mode == RecordFull
	if recording {
		if major := s.gdbMajor(ctx); major == 0 || major >= 15 {
			return
		}
	}
	s.lockBPs()
	defer s.bpMu.Unlock()
	nums := ""
	for _, w := range s.watchpoints {
		if w.Spec.Kind == WatchWrite && w.GDBNum != "" { // GDB has no software kind of the others
			nums += " " + w.GDBNum
		}
	}
	soft := ""
	if recording {
		soft = nums
	}
	if soft == s.softWatches {
		return
	}
	s.softWatches = soft
	// GDB chooses the kind again when a watchpoint is enabled.
	if recording {
		_, _ = s.conn.command(ctx, "-gdb-set can-use-hw-watchpoints 0")
	}
	if nums != "" {
		_, _ = s.conn.command(ctx, "-break-enable"+nums)
	}
	if recording {
		_, _ = s.conn.command(ctx, "-gdb-set can-use-hw-watchpoints 1")
	}
}

// Watchpoints returns a copy of the active session's watchpoints.
func (e *GDBEngine) Watchpoints() []Watchpoint {
	s := e.currentSession()
	if s == nil || s.ended.Load() {
		return nil
	}
	s.lockBPs()
	defer s.bpMu.Unlock()
	return slices.Clone(s.watchpoints)
}

// isHardwareWatchpoint reports whether GDB breakpoint num is a hardware
// watchpoint ("hw watchpoint", "read watchpoint", "acc watchpoint") rather than
// a software "watchpoint". Treats a failed query as hardware so an unrelated
// MI hiccup does not reject a valid watchpoint.
func isHardwareWatchpoint(s *gdbSession, num string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
	defer cancel()
	rec, err := s.conn.command(ctx, "-break-info "+num)
	if err != nil {
		return true
	}
	typ := extractField(rec.Line, "type")
	return typ == "" || typ != "watchpoint"
}
