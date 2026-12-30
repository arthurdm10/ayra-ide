package debug

import (
	"slices"

	"golang.org/x/arch/x86/x86asm"
)

// Unwinding runs at every stop, so its work is bounded.
const (
	maxCallFrames = 16
	maxFrameSlots = 64
	maxFrameSyms  = 32 // symbols tried as the start of one frame's function
)

// Reasons for frames that are missing, as shown to the learner.
const (
	reasonStack     = "cannot read the stack"
	reasonNoSyms    = "no symbols for this code"
	reasonNoEffect  = "cannot tell how the stack was used here"
	reasonNoCall    = "the value where the return address should be does not follow a call"
	reasonOtherCall = "the value where the return address should be follows a call to another function"
	reasonMore      = "more calls not shown"
	reasonTime      = "took too long"
)

// SlotKind is the role of a stack slot in its frame.
type SlotKind uint8

// The kinds of stack slot. SlotUnknown is the zero value, because no label is
// better than a wrong one.
const (
	SlotUnknown SlotKind = iota
	SlotLocal            // any slot of the frame without a role of its own
	SlotSaved            // a callee-saved register that the function restores
	SlotPushed           // any other pushed register
	SlotReturn           // the return address
	SlotArgc             // argc, where the outermost frame has no return address
)

// SlotLabel says what one stack slot of a frame holds.
type SlotLabel struct {
	Addr, Value uint64
	Kind        SlotKind
	Reg         string // the register of a SlotSaved or SlotPushed, such as "rbx"
	// Changed marks a saved register that differs from the last stop while the
	// return address does not. A new call from the same place can do that too, so
	// it is no proof of damage.
	Changed bool
}

// CallFrame is one function call on the stack, proven against memory: the value
// in ReturnSlot follows a call, or it did at an earlier stop (Overwritten).
type CallFrame struct {
	Func        string // "" when called through a pointer and not identified
	Entry       uint64 // 0 when Func is ""
	RIP         uint64 // where this frame is executing or will return to
	Low         uint64 // address of its first slot
	ReturnSlot  uint64 // address of the return address, or of argc if Outermost
	ReturnAddr  uint64 // the original one if Overwritten; 0 if Outermost
	ReturnSym   string // nearest symbol of ReturnAddr, such as "main+0x12"; "" if none
	Outermost   bool   // the program's entry point, which nothing called
	Overwritten bool   // the return address was replaced since it was last proven
	Found       uint64 // the value now in ReturnSlot
	// Slots runs from Low up to ReturnSlot. It stops at 64 slots, so in a large
	// frame ReturnSlot is not among them. It is empty when the outermost function
	// has popped argc, which leaves ReturnSlot below Low.
	Slots []SlotLabel
}

// frameSym is a symbol that may be the start of a function, or only a label.
type frameSym struct {
	Name string
	Addr uint64
}

// frameReader is all that unwinding knows about the stopped program.
type frameReader struct {
	qword          func(addr uint64) (uint64, bool)
	effect         func(entry uint64) stackEffect
	effectAvoiding func(entry, avoid uint64) stackEffect // without the paths through avoid
	symsBelow      func(addr uint64, n int) []frameSym   // at or below addr, nearest first, in executable memory
	callsBefore    func(ret uint64) (target uint64, direct, indirect bool)
	addressTaken   func(entry uint64) bool
	stepped        func(slot, ret uint64) bool // the shadow stack saw this call
	initialRSP     uint64                      // 0 when unknown: no frame is then the outermost
	entryPoint     uint64
	expired        func() bool // the time budget is used up
}

// frameRegs are the registers that locate a frame.
type frameRegs struct {
	rip, rsp, rbp uint64
	rbpKnown      bool
}

// frameFit is a frame with what the code of its function says about it.
type frameFit struct {
	CallFrame
	kind    fitKind
	point   stackPoint
	partial bool   // the code does not support labels beyond the return address
	target  uint64 // what the direct call before the return address calls, or 0
}

// fitKind says how well a function explains the registers.
type fitKind int

const (
	fitNone       fitKind = iota // its code does not lead to rip with this stack
	fitNoDepth                   // it leads to rip, but its return slot is unknown
	fitUnreadable                // its return slot cannot be read
	fitEntry                     // it is the entry point, at the depth it started with
	fitCalled                    // its return address follows a direct call to it
	fitPointer                   // its return address follows a call through a pointer
	fitOther                     // its return address follows a call to target
	fitNoCall                    // its return address does not follow a call
)

// unwindFrames returns the frames from the current one outward, and why it
// stopped ("" at the entry point, at main and when it left the program's own
// code). last holds the frames of the previous stop, which tell a damaged return
// address from code that cannot be worked out; it is not modified.
func unwindFrames(r frameReader, rip, rsp, rbp uint64, last []CallFrame) (frames []CallFrame, reason string) {
	if _, ok := r.qword(rsp); !ok {
		return nil, reasonStack
	}
	innermost := frameRegs{rip: rip, rsp: rsp, rbp: rbp, rbpKnown: true}
	regs := innermost
	for {
		syms := r.symsBelow(regs.rip, maxFrameSyms)
		switch {
		case len(syms) == 0 && len(frames) == 0:
			return nil, reasonNoSyms
		case len(syms) == 0:
			return frames, ""
		case len(frames) == maxCallFrames:
			return frames, reasonMore
		}
		f, reason := r.fit(syms, regs, last)
		if reason != "" {
			return frames, reason
		}
		// A function too far up the stack for fit to try may be the one that runs.
		if len(frames) > 0 && f.Entry != 0 && f.Entry != frames[0].Entry {
			c := r.explain(frameSym{Name: f.Func, Addr: f.Entry}, innermost)
			// The last stop proved a frame that is now Overwritten, so only as good a
			// proof counts against it. fit puts it before the others too.
			rival := (c.kind == fitCalled || !frames[0].Overwritten) && r.rivals(c, frames[0].Entry)
			switch {
			case r.expired(): // the walks may have been cut short
				return frames, reasonTime
			case rival:
				return nil, reasonNoEffect
			}
		}
		old := rememberedFrame(last, f.Entry, f.ReturnSlot)
		f.Slots = r.labelSlots(f, old)
		frames = append(frames, f.CallFrame)
		// C startup code calls main through a pointer, and its frames are not
		// the learner's.
		if f.Outermost || f.kind == fitPointer && f.Func == "main" {
			return frames, ""
		}
		rbp, known := r.callerRBP(f, regs, old)
		regs = frameRegs{rip: f.ReturnAddr, rsp: f.ReturnSlot + 8, rbp: rbp, rbpKnown: known}
	}
}

// explain says how the function sym explains regs. Only what f.kind says is
// known is set.
func (r frameReader) explain(sym frameSym, regs frameRegs) (f frameFit) {
	eff := r.effect(sym.Addr)
	p, ok := eff.Points[regs.rip]
	f = frameFit{
		CallFrame: CallFrame{Func: sym.Name, Entry: sym.Addr, RIP: regs.rip},
		point:     p, partial: eff.Indirect,
	}
	var slot uint64
	switch {
	case !ok:
		return f
	case p.RSPKnown:
		slot = regs.rsp - uint64(p.RSP)
	case p.RBPKnown && regs.rbpKnown:
		slot = regs.rbp - uint64(p.RBP)
	default:
		f.kind = fitNoDepth
		return f
	}
	value, ok := r.qword(slot)
	outer := sym.Addr == r.entryPoint && r.initialRSP != 0 && slot == r.initialRSP
	switch {
	case !ok:
		f.kind = fitUnreadable
		return f
	// Below rsp only leftovers of earlier calls remain. The entry point has no
	// return address to prove and may have popped argc.
	case slot < regs.rsp && !outer:
		return f
	}
	f.Low, f.ReturnSlot = regs.rsp+(slot-regs.rsp)%8, slot
	f.ReturnAddr, f.Found = value, value
	if outer {
		f.Outermost, f.ReturnAddr = true, 0
		f.kind = fitEntry
		return f
	}
	target, direct, indirect := r.callsBefore(value)
	f.target = target
	switch {
	case direct && target == sym.Addr:
		f.kind = fitCalled
	case indirect:
		f.kind = fitPointer
	case direct:
		f.kind = fitOther
	default:
		f.kind = fitNoCall
	}
	return f
}

// leadsTo reports whether the code of the function at entry reaches addr, as it
// does for a label inside that function.
func (r frameReader) leadsTo(entry, addr uint64) bool {
	_, ok := r.effect(entry).Points[addr]
	return ok
}

// rivals reports whether the function of c may be running instead of the one at
// proven. It is not when all its code was followed and leads to rip only through
// the first instruction of the proven function, which then runs either way. Nor is
// a label inside the proven function from which the depth is unknown.
func (r frameReader) rivals(c frameFit, proven uint64) bool {
	switch {
	case c.kind != fitCalled && c.kind != fitEntry && c.kind != fitNoDepth,
		c.kind == fitNoDepth && r.leadsTo(proven, c.Entry):
		return false
	case !r.leadsTo(c.Entry, proven):
		return true
	}
	_, ok := r.effectAvoiding(c.Entry, proven).Points[c.RIP]
	return ok || c.partial
}

// fit finds the function that regs are in, among syms, the entry point and the
// functions that the possible return addresses were called for. reason is "" when
// it found one.
//
// A return address that an earlier call left on the stack can fit as well as the
// real one, so a direct call proves a function only when nothing else can be it.
func (r frameReader) fit(syms []frameSym, regs frameRegs, last []CallFrame) (f frameFit, reason string) {
	reason = reasonNoEffect
	var called []frameFit // proven by a direct call
	var rivals []frameFit // these and the others that may be running instead
	var damaged, outermost *frameFit
	var viaPointer []frameFit // their slot follows a call through a pointer
	unsure := false           // code that was not followed may lead to rip
	near := len(syms)
	syms = r.withCalled(syms, regs.rsp)
	for i := 0; i < len(syms); i++ {
		sym := syms[i]
		if i > 0 && sym.Addr == syms[i-1].Addr {
			continue
		}
		if r.expired() {
			return frameFit{}, reasonTime
		}
		c := r.explain(sym, regs)
		switch c.kind {
		case fitNone:
			unsure = unsure || c.partial
			continue
		case fitNoDepth:
			unsure = true
			rivals = append(rivals, c)
			continue
		case fitUnreadable:
			if reason == reasonNoEffect {
				reason = reasonStack
			}
			continue
		case fitEntry:
			// A nearer function with a damaged return address goes before the entry
			// point: the walk of _start can run past its exit into that function.
			rivals = append(rivals, c)
			if damaged == nil {
				outermost = &c
			}
			continue
		case fitCalled:
			called, rivals = append(called, c), append(rivals, c)
			continue
		case fitPointer:
			viaPointer = append(viaPointer, c)
			continue
		case fitOther:
			reason = reasonOtherCall
			// The function that was called may have jumped here, from anywhere. When
			// its code cannot rule that out, the value is no proof of damage.
			to, ok := r.symAt(c.target)
			if !ok {
				continue
			}
			if i < near && !hasSym(syms, c.target) {
				syms = append(syms, to)
			}
			if r.effect(c.target).Indirect {
				continue
			}
		case fitNoCall:
			if reason != reasonOtherCall {
				reason = reasonNoCall
			}
		}
		if old := rememberedFrame(last, sym.Addr, c.ReturnSlot); damaged == nil && old != nil && old.ReturnAddr != c.Found {
			c.Overwritten, c.ReturnAddr = true, old.ReturnAddr
			damaged = &c
		}
	}
	proven := slices.IndexFunc(called, func(f frameFit) bool {
		return !slices.ContainsFunc(rivals, func(c frameFit) bool { return c.Entry != f.Entry && r.rivals(c, f.Entry) })
	})
	switch {
	case r.expired(): // the last function may not have been looked at
		return frameFit{}, reasonTime
	case proven >= 0: // at most one: of two, one leads to rip without the other
		return called[proven], ""
	case len(called) > 0:
		return frameFit{}, reasonNoEffect
	case outermost != nil:
		return *outermost, ""
	}
	// A label inside the function can fit the same slot, so a name needs one
	// check that only a single candidate passes.
	for _, named := range []func(frameFit) bool{
		func(c frameFit) bool { return r.addressTaken(c.Entry) },
		func(c frameFit) bool { return r.stepped(c.ReturnSlot, c.ReturnAddr) },
		func(c frameFit) bool {
			old := rememberedFrame(last, c.Entry, c.ReturnSlot)
			return old != nil && old.ReturnAddr == c.ReturnAddr
		},
	} {
		var found []frameFit
		for _, c := range viaPointer {
			if r.expired() { // a search for an address can take long
				return frameFit{}, reasonTime
			}
			if named(c) {
				found = append(found, c)
			}
		}
		if len(found) == 1 {
			return found[0], ""
		}
	}
	switch {
	case damaged != nil:
		return *damaged, ""
	case len(viaPointer) > 0:
		f = viaPointer[0]
		f.Func, f.Entry, f.partial = "", 0, true
		return f, ""
	case unsure:
		reason = reasonNoEffect
	}
	return frameFit{}, reason
}

// withCalled returns syms, the entry point and the functions that the stack from
// rsp up holds return addresses of: one that jumped here need not be near rip.
func (r frameReader) withCalled(syms []frameSym, rsp uint64) []frameSym {
	all := slices.Clip(syms) // appending must not write to the reader's slice
	if to, ok := r.symAt(r.entryPoint); ok && !hasSym(all, to.Addr) {
		all = append(all, to)
	}
	most := len(all) + maxFrameSyms
	for i := range uint64(maxFrameSlots) {
		value, ok := r.qword(rsp + i*8)
		if !ok || len(all) == most {
			break
		}
		target, direct, _ := r.callsBefore(value)
		if !direct || hasSym(all, target) {
			continue
		}
		if to, ok := r.symAt(target); ok {
			all = append(all, to)
		}
	}
	return all
}

// symAt returns the symbol at exactly addr.
func (r frameReader) symAt(addr uint64) (frameSym, bool) {
	syms := r.symsBelow(addr, 1)
	if len(syms) == 0 || syms[0].Addr != addr {
		return frameSym{}, false
	}
	return syms[0], true
}

func hasSym(syms []frameSym, addr uint64) bool {
	return slices.ContainsFunc(syms, func(s frameSym) bool { return s.Addr == addr })
}

// rememberedFrame returns the frame of the function at entry with this return
// slot, or nil.
func rememberedFrame(last []CallFrame, entry, slot uint64) *CallFrame {
	i := slices.IndexFunc(last, func(f CallFrame) bool { return entry != 0 && f.Entry == entry && f.ReturnSlot == slot })
	if i < 0 {
		return nil
	}
	return &last[i]
}

// labelSlots reads and labels the slots of f. old is the same frame at the last
// stop, or nil.
func (r frameReader) labelSlots(f frameFit, old *CallFrame) []SlotLabel {
	var slots []SlotLabel
	for a := f.Low; a <= f.ReturnSlot && len(slots) < maxFrameSlots; a += 8 {
		v, ok := r.qword(a)
		if !ok {
			break
		}
		l := SlotLabel{Addr: a, Value: v}
		push := slices.IndexFunc(f.point.Pushes, func(p slotPush) bool { return f.ReturnSlot+uint64(p.Off) == a })
		switch {
		case a == f.ReturnSlot && !f.Outermost:
			l.Kind = SlotReturn
		case a == f.ReturnSlot && push < 0: // the program can pop argc and push over it
			if !f.point.Popped {
				l.Kind = SlotArgc
			}
		case f.partial:
		case push < 0:
			// With rsp unknown, a push may have gone unrecorded.
			if f.point.RSPKnown {
				l.Kind = SlotLocal
			}
		default:
			l.Kind, l.Reg = SlotPushed, f.point.Pushes[push].Reg
			if f.point.Pushes[push].Saved {
				l.Kind = SlotSaved
				before, ok := savedValue(old, a, l.Reg)
				l.Changed = ok && old.ReturnAddr == f.Found && before != v
			}
		}
		slots = append(slots, l)
	}
	return slots
}

// savedValue returns what the frame, which may be nil, had saved of reg at addr.
func savedValue(f *CallFrame, addr uint64, reg string) (uint64, bool) {
	if f == nil {
		return 0, false
	}
	i := slices.IndexFunc(f.Slots, func(l SlotLabel) bool { return l.Addr == addr && l.Kind == SlotSaved && l.Reg == reg })
	if i < 0 {
		return 0, false
	}
	return f.Slots[i].Value, true
}

// callerRBP returns rbp as the caller of f had it, if the code shows where it is.
// What overwrote a return address has likely passed over the saved rbp below it,
// so that one comes from the last stop.
func (r frameReader) callerRBP(f frameFit, regs frameRegs, old *CallFrame) (uint64, bool) {
	if f.partial {
		return 0, false
	}
	pushed := false
	for _, p := range f.point.Pushes {
		if p.Reg != "rbp" {
			continue
		}
		pushed = true
		if !p.Saved {
			continue
		}
		addr := f.ReturnSlot + uint64(p.Off)
		if f.Overwritten {
			return savedValue(old, addr, "rbp")
		}
		return r.qword(addr)
	}
	return regs.rbp, regs.rbpKnown && !pushed && !f.point.RBPKnown
}

// callBefore decodes the call that ends at ret; code holds the bytes up to ret,
// of which the last 7 matter. The bytes can be read as calls of different
// lengths, so direct and indirect may both be set.
func callBefore(code []byte, ret uint64) (target uint64, direct, indirect bool) {
	for n := 2; n <= min(7, len(code)); n++ {
		inst, ok := decodeInsn(code[len(code)-n:])
		if !ok || inst.Op != x86asm.CALL || inst.Len != n {
			continue
		}
		if rel, ok := inst.Args[0].(x86asm.Rel); ok {
			target, direct = ret+uint64(int64(rel)), true
		} else {
			indirect = true
		}
	}
	return target, direct, indirect
}
