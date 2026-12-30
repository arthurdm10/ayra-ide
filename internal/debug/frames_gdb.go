package debug

import (
	"context"
	"encoding/binary"
	"fmt"
	"slices"
	"strings"
	"time"
)

const (
	// unwindBudget is the time after which unwinding gives up at a stop, so that a
	// large function cannot hold up stepping. What was read is kept, and the next
	// stop gets further.
	unwindBudget = 250 * time.Millisecond

	unwindCodeStep  = 256 // bytes of code disassembled at a time
	unwindStackStep = 512 // bytes of memory read at a time; divides a page
)

// newRunCommands restart the program or move it elsewhere, so what the stack
// held before says nothing about it.
var newRunCommands = [][2]string{{"run", "r"}, {"start", "star"}, {"starti", "starti"}, {"jump", "j"}}

// movesStack reports whether the console command word, followed by rest, leaves
// the stack unrelated to the last stop: it starts another run, or record goto
// or a checkpoint's restart goes to another time.
func movesStack(word, rest string) bool {
	return namesCommand(word, newRunCommands...) || namesCommand(word, [2]string{"restart", "res"}) ||
		namesCommand(word, [2]string{"record", "rec"}) && strings.HasPrefix(strings.TrimSpace(rest), "g")
}

// frameMemory is what unwinding keeps from one stop to the next. gatherMu guards
// it.
type frameMemory struct {
	budget     time.Duration
	started    bool        // the first stop was seen
	initialRSP uint64      // rsp at the program's entry point, 0 if the first stop was not there
	last       []CallFrame // the frames of the last stop; nil once they cannot be compared
	insns      map[uint64]DisasmLine
	effects    map[uint64]stackEffect // by entry
	calls      map[uint64]callSite    // by return address
}

// callSite is what callBefore says of a return address.
type callSite struct {
	target           uint64
	direct, indirect bool
}

// forgetCode drops what was read of the program's code.
func (f *frameMemory) forgetCode() {
	clear(f.insns)
	clear(f.effects)
	clear(f.calls)
}

// unwind sets the call frames of snap and extends its stack to cover them. When
// it fails it leaves a reason, never an error. preserveDelta says that the
// program did not run since the last stop, whose frames then stay the ones to
// compare with. Caller must hold s.gatherMu.
func (s *gdbSession) unwind(ctx context.Context, snap *Snapshot, preserveDelta bool) {
	f := &s.frames
	r := s.frameReader(ctx, snap)
	if !f.started {
		f.started = true
		if snap.RIP == r.entryPoint {
			f.initialRSP = snap.RSP
			r.initialRSP = snap.RSP
		}
	}
	if preserveDelta && snap.RIP != s.lastRIP { // moved by a console command
		f.last = nil
	}
	snap.Frames, snap.FramesReason = unwindFrames(r, snap.RIP, snap.RSP, snap.RBP, f.last)

	slots := 0
	for i, fr := range snap.Frames {
		snap.Frames[i].ReturnSym = s.syms.resolve(fr.ReturnAddr)
		if fr.ReturnSlot >= snap.RSP { // else its argc was popped
			slots = int(min((fr.ReturnSlot-snap.RSP)/8+1, maxFrameSlots))
		}
	}
	for i := len(snap.Stack); i < slots; i++ {
		addr := snap.RSP + uint64(i)*8
		v, ok := r.qword(addr)
		if !ok {
			break
		}
		snap.Stack = append(snap.Stack, StackSlot{
			Offset: i * 8, Address: addr, Value: v,
			Symbol: s.syms.resolve(v), Class: ClassifyPointer(v, snap.VMMap),
		})
	}

	if preserveDelta || snap.FramesReason == reasonTime { // the older frames still tell damage
		return
	}
	if len(snap.Frames) == 0 { // as in a library; the calls below rsp have returned
		f.last = slices.DeleteFunc(f.last, func(fr CallFrame) bool { return fr.ReturnSlot < snap.RSP })
		return
	}
	last := slices.Clone(snap.Frames)
	for i, fr := range last {
		if fr.Overwritten { // its slots are likely damaged too
			last[i].Slots = rememberedFrame(f.last, fr.Entry, fr.ReturnSlot).Slots
		}
	}
	f.last = last
}

// frameReader returns the view of the stopped program that unwinding has.
func (s *gdbSession) frameReader(ctx context.Context, snap *Snapshot) frameReader {
	f := &s.frames
	if f.insns == nil {
		f.insns, f.effects = map[uint64]DisasmLine{}, map[uint64]stackEffect{}
		f.calls = map[uint64]callSite{}
	}
	deadline := time.Now().Add(f.budget)
	expired := func() bool { return ctx.Err() != nil || time.Now().After(deadline) }

	// Reading a block at a time makes one request serve many slots.
	blocks := map[uint64][]byte{}
	read := func(addr, n uint64) []byte {
		var out []byte
		for n > 0 {
			at := addr % unwindStackStep
			block, seen := blocks[addr-at]
			if !seen {
				block, _ = s.readMemory(ctx, fmt.Sprintf("0x%x", addr-at), unwindStackStep)
				blocks[addr-at] = block
			}
			if at >= uint64(len(block)) {
				return nil
			}
			part := block[at:min(at+n, uint64(len(block)))]
			out = append(out, part...)
			addr += uint64(len(part))
			n -= uint64(len(part))
		}
		return out
	}
	insnAt := func(addr uint64) (DisasmLine, bool) {
		if l, ok := f.insns[addr]; ok {
			return l, true
		}
		seg, ok := s.syms.codeSegment(addr)
		if !ok || expired() {
			return DisasmLine{}, false
		}
		// Mode 2 leaves out the source: between two instructions there can be more
		// of it than one answer may hold (miMaxLine).
		args := fmt.Sprintf("-s 0x%x -e 0x%x", addr, min(addr+unwindCodeStep, seg.vaddr+seg.memsz))
		for _, l := range s.disasmMode(ctx, args, "2") {
			f.insns[l.Address] = l
		}
		l, ok := f.insns[addr]
		return l, ok
	}

	r := frameReader{
		qword: func(addr uint64) (uint64, bool) {
			b := read(addr, 8)
			if b == nil {
				return 0, false
			}
			return binary.LittleEndian.Uint64(b), true
		},
		effect: func(entry uint64) stackEffect {
			if e, ok := f.effects[entry]; ok {
				return e
			}
			e := analyzeStack(entry, insnAt)
			if expired() { // the walk may be cut short, which proves nothing
				return stackEffect{Entry: entry, Indirect: true}
			}
			f.effects[entry] = e
			return e
		},
		effectAvoiding: func(entry, avoid uint64) stackEffect {
			return analyzeStackAvoiding(entry, avoid, insnAt)
		},
		symsBelow: s.syms.below,
		callsBefore: func(ret uint64) (target uint64, direct, indirect bool) {
			if len(snap.VMMap) > 0 && ClassifyPointer(ret-1, snap.VMMap) != "code" {
				return 0, false, false
			}
			c, seen := f.calls[ret]
			if !seen {
				code := read(ret-7, 7)
				c.target, c.direct, c.indirect = callBefore(code, ret)
				if code != nil {
					f.calls[ret] = c
				}
			}
			return c.target, c.direct, c.indirect
		},
		addressTaken: s.syms.addressTaken,
		stepped: func(slot, ret uint64) bool {
			return s.shadow.valid && slices.ContainsFunc(s.shadow.frames, func(c shadowFrame) bool {
				return c.entryRSP == slot && c.returnAddr == ret
			})
		},
		initialRSP: f.initialRSP,
		expired:    expired,
	}
	if bias, ok := s.syms.loadBias(); ok {
		r.entryPoint = s.syms.entry + bias
	}
	return r
}
