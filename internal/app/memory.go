package app

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"asm-ide/internal/debug"
)

const defaultMemoryReadLen = 128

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

	// Match optional $reg or reg name against snapshot registers.
	regName := strings.ToUpper(strings.TrimPrefix(base, "$"))
	for _, r := range snap.Registers {
		if r.Name == regName {
			if hasOffset {
				return uint64(int64(r.Value) + offset), false, nil
			}
			return r.Value, false, nil
		}
	}
	if regName == "RSP" && snap.RSP != 0 {
		return uint64(int64(snap.RSP) + offset), false, nil
	}
	if regName == "RBP" && snap.RBP != 0 {
		return uint64(int64(snap.RBP) + offset), false, nil
	}
	if regName == "RIP" && snap.RIP != 0 {
		return uint64(int64(snap.RIP) + offset), false, nil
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
		}
		c.mu.Unlock()
		if committed {
			c.notify()
		}
		return
	}

	reg, err := dbg.ReadMemoryRange(addr, defaultMemoryReadLen)
	c.mu.Lock()
	committed := !c.closed && c.debugGen == gen && c.memSeq == seq
	if committed {
		if err != nil {
			c.memErr = err.Error()
		} else {
			c.memRegion = reg
			c.memErr = ""
		}
	}
	c.mu.Unlock()
	if committed {
		c.notify()
	}
}
