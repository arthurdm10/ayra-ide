package app

import (
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/arthurdm10/ayra-ide/internal/debug"
)

const defaultMemoryReadLen = 128

// MaxMemoryLen is the most bytes one memory view or dump can read.
const MaxMemoryLen = 4096

// ResolveAddressExpr parses a register/hex/decimal address expression against
// snap. Bare symbol identifiers return needsEngine=true so the caller can
// resolve them via debug.Engine.EvalAddress.
func ResolveAddressExpr(expr string, snap debug.Snapshot) (addr uint64, needsEngine bool, err error) {
	s := strings.TrimSpace(expr)
	if s == "" {
		return 0, false, errors.New("address expression is empty")
	}
	if strings.ContainsAny(s, "\x00\r\n") {
		return 0, false, errors.New("address expression contains unsupported control character")
	}

	// Check for literal unsigned address first (e.g. 0x401000 or 4198400).
	if v, ok := parseUintAuto(s); ok {
		return v, false, nil
	}

	// Split optional +/- offset on the rightmost operator after index 0.
	base := s
	var offset int64
	hasOffset := false
	if idx := strings.LastIndexAny(s[1:], "+-"); idx >= 0 {
		opIdx := idx + 1
		base = strings.TrimSpace(s[:opIdx])
		op := s[opIdx]
		rhs := strings.TrimSpace(s[opIdx+1:])
		if rhs == "" {
			return 0, false, fmt.Errorf("missing offset in %q", s)
		}
		mag, ok := parseUintAuto(rhs)
		if !ok {
			return 0, false, fmt.Errorf("invalid offset %q in %q", rhs, s)
		}
		if op == '-' {
			offset = -int64(mag)
		} else {
			offset = int64(mag)
		}
		hasOffset = true
	}

	// Match optional $reg or reg name against snapshot registers. RIP and RSP
	// come first: their rows hold offsets when a segment has a base.
	regName := strings.ToUpper(strings.TrimPrefix(base, "$"))
	if snap.Machine != nil { // the Stack tab names them by the mode
		switch regName {
		case "SP", "ESP":
			regName = "RSP"
		case "IP", "EIP":
			regName = "RIP"
		}
	}
	if regName == "RSP" && snap.RSP != 0 {
		return uint64(int64(snap.RSP) + offset), false, nil
	}
	if regName == "RIP" && snap.RIP != 0 {
		return uint64(int64(snap.RIP) + offset), false, nil
	}
	for _, r := range snap.Registers {
		if r.Name == regName {
			if hasOffset {
				return uint64(int64(r.Value) + offset), false, nil
			}
			return r.Value, false, nil
		}
	}
	if regName == "RBP" && snap.RBP != 0 {
		return uint64(int64(snap.RBP) + offset), false, nil
	}

	// Reject obvious punctuation errors; delegate bare identifiers / &sym to GDB.
	if isValidSymbolExpr(s) {
		return 0, true, nil
	}
	return 0, false, fmt.Errorf("invalid address expression %q", s)
}

func parseUintAuto(s string) (uint64, bool) {
	if s == "" {
		return 0, false
	}
	if strings.HasPrefix(s, "0x") || strings.HasPrefix(s, "0X") {
		v, err := strconv.ParseUint(s[2:], 16, 64)
		return v, err == nil
	}
	v, err := strconv.ParseUint(s, 10, 64)
	return v, err == nil
}

func isValidSymbolExpr(s string) bool {
	s = strings.TrimPrefix(s, "&")
	if s == "" {
		return false
	}
	for i, r := range s {
		isLetter := (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || r == '_' || r == '.'
		isDigit := r >= '0' && r <= '9'
		if i == 0 && !isLetter {
			return false
		}
		if !isLetter && !isDigit {
			return false
		}
	}
	return true
}

// JumpMemory sets the Memory inspector expression (register, hex literal,
// offset expression, or ELF symbol) and immediately refreshes when paused.
func (c *Controller) JumpMemory(expr string) {
	expr = strings.TrimSpace(expr)
	if expr == "" {
		return
	}
	c.mu.Lock()
	c.memExpr = expr
	c.memErr = ""
	c.memSeq++
	seq := c.memSeq
	canRefresh := !c.closed && c.debugState == DebugStopped && c.dbg != nil
	gen := c.debugGen
	if canRefresh {
		c.wg.Go(func() { c.refreshMemory(gen, seq) })
	}
	c.mu.Unlock()
	c.notify()
}

// SetMemoryLength sets how many bytes the memory view reads, clamped to
// 1..4096. It applies from the next read.
func (c *Controller) SetMemoryLength(n int) {
	c.mu.Lock()
	c.memLen = min(max(n, 1), MaxMemoryLen)
	c.mu.Unlock()
}

// SetMemoryGroup sets the Memory/Hex byte grouping (1, 2, 4, or 8 bytes).
func (c *Controller) SetMemoryGroup(n int) {
	switch n {
	case 1, 2, 4, 8:
	default:
		return
	}
	c.mu.Lock()
	c.memGroup = n
	c.mu.Unlock()
	c.notify()
}

// ToggleMemoryASCII shows or hides the ASCII column in the Memory/Hex inspector.
func (c *Controller) ToggleMemoryASCII() {
	c.mu.Lock()
	c.memASCII = !c.memASCII
	c.mu.Unlock()
	c.notify()
}

func (c *Controller) refreshMemory(gen, seq uint64) {
	c.mu.Lock()
	if c.closed || c.debugGen != gen || c.memSeq != seq || c.debugState != DebugStopped || c.dbg == nil {
		c.mu.Unlock()
		return
	}
	dbg := c.dbg
	expr := c.memExpr
	if expr == "" {
		expr = "rsp"
	}
	snap := c.debugSnap
	length := c.memLen
	c.mu.Unlock()

	addr, needsEngine, err := ResolveAddressExpr(expr, snap)
	if err == nil && needsEngine {
		addr, err = dbg.EvalAddress(expr)
	}
	if err != nil {
		c.mu.Lock()
		committed := !c.closed && c.debugGen == gen && c.memSeq == seq
		if committed {
			c.memErr = err.Error()
			c.memDone = seq
		}
		c.mu.Unlock()
		if committed {
			c.notify()
		}
		return
	}

	// Without the bytes below the view the marks are only less complete, so an
	// error here is not one of the view.
	var below debug.MemoryRegion
	if addr >= memBelowLen {
		if r, err := dbg.ReadMemoryRange(addr-memBelowLen, memBelowLen); err == nil {
			below = r
		}
	}
	reg, err := dbg.ReadMemoryRange(addr, length)
	seen := reg
	if len(below.Data) == memBelowLen {
		seen = debug.MemoryRegion{
			Address: below.Address,
			Data:    slices.Concat(below.Data, reg.Data),
			Valid:   slices.Concat(below.Valid, reg.Valid),
		}
	}
	c.mu.Lock()
	committed := !c.closed && c.debugGen == gen && c.memSeq == seq
	if committed {
		c.memDone = seq
		if err != nil {
			c.memErr = err.Error()
		} else {
			c.memRegion = reg
			// Resumed meanwhile, these may be bytes the program wrote after the
			// stop. Kept as the stop's, they would hide that change at the next.
			if c.debugState == DebugStopped {
				c.memSeen = seen
			}
			c.memChanged = changedBytes(c.memPrev, reg)
			c.memErr = ""
		}
	}
	c.mu.Unlock()
	if committed {
		c.notify()
	}
}

// memBelowLen is how many bytes below the view each stop also remembers. A push
// or a call writes just below rsp, which the next stop then shows; without them
// those bytes would have no earlier value to differ from.
const memBelowLen = 64

func (c *Controller) clearMemoryLocked() {
	c.memRegion, c.memSeen, c.memPrev = debug.MemoryRegion{}, debug.MemoryRegion{}, debug.MemoryRegion{}
	c.memChanged = nil
}

// changedBytes marks the bytes of cur that hold another value in prev. It
// compares by address, because a view that follows rsp moves on every push. A
// byte missing or unreadable in either region is not marked. It returns nil
// when nothing changed.
func changedBytes(prev, cur debug.MemoryRegion) []bool {
	var changed []bool
	for i, b := range cur.Data {
		// Below prev.Address this wraps to a huge offset, which is out of range too.
		off := cur.Address + uint64(i) - prev.Address
		if off >= uint64(len(prev.Data)) || !prev.Valid[off] || !cur.Valid[i] || prev.Data[off] == b {
			continue
		}
		if changed == nil {
			changed = make([]bool, len(cur.Data))
		}
		changed[i] = true
	}
	return changed
}

const maxLiveWriteBytes = 64

// ParseUintValue parses a 64-bit register edit string as 0x-prefixed hex,
// unsigned decimal, or signed negative decimal (two's complement).
func ParseUintValue(s string) (uint64, error) {
	trimmed := strings.TrimSpace(s)
	if trimmed == "" {
		return 0, errors.New("value is empty")
	}
	if strings.HasPrefix(trimmed, "-") {
		v, err := strconv.ParseInt(trimmed, 10, 64)
		if err != nil {
			return 0, fmt.Errorf("invalid signed integer %q: %w", trimmed, err)
		}
		return uint64(v), nil
	}
	if strings.HasPrefix(trimmed, "0x") || strings.HasPrefix(trimmed, "0X") {
		v, err := strconv.ParseUint(trimmed[2:], 16, 64)
		if err != nil {
			return 0, fmt.Errorf("invalid hex value %q: %w", trimmed, err)
		}
		return v, nil
	}
	v, err := strconv.ParseUint(trimmed, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("invalid integer value %q: %w", trimmed, err)
	}
	return v, nil
}

// ParseHexBytes parses 1..64 bytes written as compact hex ("deadbeef") or
// whitespace-separated hex ("de ad be ef").
func ParseHexBytes(s string) ([]byte, error) {
	var b strings.Builder
	for _, r := range s {
		switch r {
		case ' ', '\t', '\n', '\r', '_':
			continue
		default:
			b.WriteRune(r)
		}
	}
	compact := b.String()
	if compact == "" {
		return nil, errors.New("hex bytes string is empty")
	}
	if len(compact)%2 != 0 {
		return nil, errors.New("hex bytes must have an even number of digits")
	}
	data, err := hex.DecodeString(compact)
	if err != nil {
		return nil, fmt.Errorf("invalid hex bytes: %w", err)
	}
	if len(data) > maxLiveWriteBytes {
		return nil, fmt.Errorf("write length %d exceeds maximum of %d bytes", len(data), maxLiveWriteBytes)
	}
	return data, nil
}

// WriteMemoryBytes writes data to addr on the paused debug target and refreshes
// the Memory inspector view on success.
func (c *Controller) WriteMemoryBytes(addr uint64, data []byte) {
	if len(data) == 0 {
		c.AppendLog("[debug] write memory: byte slice is empty")
		return
	}
	if len(data) > maxLiveWriteBytes {
		c.AppendLog(fmt.Sprintf("[debug] write memory: length %d exceeds %d bytes", len(data), maxLiveWriteBytes))
		return
	}
	c.mu.Lock()
	if c.closed || c.debugState != DebugStopped || c.dbg == nil || c.historyCursor >= 0 {
		c.mu.Unlock()
		c.AppendLog("[debug] write memory requires the live paused debug session (return to Live to edit)")
		return
	}
	dbg := c.dbg
	gen := c.debugGen
	payload := slices.Clone(data)
	c.wg.Go(func() {
		if err := dbg.WriteMemory(addr, payload); err != nil {
			c.AppendLog("[debug] " + err.Error())
			return
		}
		c.mu.Lock()
		if !c.closed && c.debugGen == gen && c.debugState == DebugStopped {
			c.memSeq++
			seq := c.memSeq
			c.wg.Go(func() { c.refreshMemory(gen, seq) })
			c.refreshValuesLocked()
		}
		c.mu.Unlock()
		c.AppendLog(fmt.Sprintf("[debug] wrote %d byte(s) at 0x%x", len(payload), addr))
	})
	c.mu.Unlock()
}

// WriteMemoryExpr resolves addrExpr and parses hexStr, then writes the bytes
// to the paused debug target.
func (c *Controller) WriteMemoryExpr(addrExpr, hexStr string) {
	data, err := ParseHexBytes(hexStr)
	if err != nil {
		c.AppendLog("[debug] write memory: " + err.Error())
		return
	}
	c.mu.Lock()
	if c.closed || c.debugState != DebugStopped || c.dbg == nil || c.historyCursor >= 0 {
		c.mu.Unlock()
		c.AppendLog("[debug] write memory requires the live paused debug session (return to Live to edit)")
		return
	}
	expr := strings.TrimSpace(addrExpr)
	if expr == "" {
		expr = c.memExpr
	}
	if expr == "" {
		expr = "rsp"
	}
	snap := c.debugSnap
	dbg := c.dbg
	gen := c.debugGen
	c.wg.Go(func() {
		addr, needsEngine, rErr := ResolveAddressExpr(expr, snap)
		if rErr == nil && needsEngine {
			addr, rErr = dbg.EvalAddress(expr)
		}
		if rErr != nil {
			c.AppendLog("[debug] write memory: " + rErr.Error())
			return
		}
		if wErr := dbg.WriteMemory(addr, data); wErr != nil {
			c.AppendLog("[debug] " + wErr.Error())
			return
		}
		c.mu.Lock()
		if !c.closed && c.debugGen == gen && c.debugState == DebugStopped {
			c.memSeq++
			seq := c.memSeq
			c.wg.Go(func() { c.refreshMemory(gen, seq) })
			c.refreshValuesLocked()
		}
		c.mu.Unlock()
		c.AppendLog(fmt.Sprintf("[debug] wrote %d byte(s) at 0x%x", len(data), addr))
	})
	c.mu.Unlock()
}
