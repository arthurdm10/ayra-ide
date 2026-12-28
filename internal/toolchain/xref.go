package toolchain

import (
	"bytes"
	"cmp"
	"context"
	"encoding/hex"
	"errors"
	"slices"
	"strings"
)

// XrefKind is how an instruction refers to an address.
type XrefKind uint8

const (
	// XrefCall is a direct call.
	XrefCall XrefKind = iota
	// XrefJump is a direct jump, loop or xbegin.
	XrefJump
	// XrefData is an address objdump notes beside an instruction: a RIP-relative
	// load, store or lea, or a call or jump through a pointer kept there.
	XrefData
)

// Xref is one reference to an address.
type Xref struct {
	From int // index into Disassembly.Insns
	Kind XrefKind
}

// SymbolNote is "<Symbol>", to show beside Text, and "" when there is no symbol
// or Text already names it, as a direct branch does. A second symbol follows.
func (in *Insn) SymbolNote() string {
	if in.Symbol == "" {
		return ""
	}
	note := "<" + in.Symbol + ">"
	if in.Symbol2 != "" {
		return note + " <" + in.Symbol2 + ">"
	}
	if strings.Contains(in.Text, note) {
		return ""
	}
	return note
}

// dest is where x points: the address, and for an object file the section,
// which is 0 otherwise.
func (d *Disassembly) dest(x Xref) (section int32, addr uint64) {
	in := &d.Insns[x.From]
	if d.rel {
		section = in.Section
	}
	if in.HasTarget {
		return section, in.Target
	}
	return section, in.Ref
}

func (d *Disassembly) compareDest(x Xref, section int32, addr uint64) int {
	s, a := d.dest(x)
	return cmp.Or(cmp.Compare(s, section), cmp.Compare(a, addr))
}

// buildXrefs indexes the references by destination. rel says that d lists an
// object file, whose sections have their own address spaces.
func (d *Disassembly) buildXrefs(rel bool) {
	d.rel, d.stubs = rel, map[string]int{}
	for i := range d.Insns {
		in := &d.Insns[i]
		kind := XrefData
		switch {
		case in.HasTarget:
			kind = XrefJump
			if m, _ := mnemonic(in.Text); m == "call" || m == "callq" {
				kind = XrefCall
			}
			// Only the name objdump prints beside a branch tells a stub.
			if name, ok := strings.CutSuffix(in.Symbol, "@plt"); ok {
				if _, seen := d.stubs[name]; !seen {
					d.stubs[name] = i
				}
			}
		case !in.HasRef:
			continue
		}
		d.xrefs = append(d.xrefs, Xref{i, kind})
	}
	slices.SortFunc(d.xrefs, func(a, b Xref) int {
		section, addr := d.dest(b)
		return cmp.Or(d.compareDest(a, section, addr), cmp.Compare(a.From, b.From))
	})
}

// XrefsTo returns the instructions that call, jump or refer to addr, sorted by
// From. section matters for object files only, whose sections all start at 0.
// Only the listed instructions are covered, and only the references objdump
// resolves: an address in an immediate, as in "mov esi,0x403030", is not one.
// The result is shared and must not be changed.
func (d *Disassembly) XrefsTo(addr uint64, section int32) []Xref {
	if !d.rel {
		section = 0
	}
	lo, _ := slices.BinarySearchFunc(d.xrefs, addr, func(x Xref, a uint64) int { return d.compareDest(x, section, a) })
	// Equal counting as less finds the first reference past addr.
	hi, _ := slices.BinarySearchFunc(d.xrefs, addr, func(x Xref, a uint64) int { return cmp.Or(d.compareDest(x, section, a), -1) })
	return d.xrefs[lo:hi:hi]
}

// ImportUse returns the first instruction that branches to the PLT stub of the
// import name or calls it through a GOT slot; failing that, the first other one
// that refers to such a slot, as the stub does. info is the listed file's.
func (d *Disassembly) ImportUse(info *ELFInfo, name string) (int, bool) {
	use, called := d.stubs[name]
	other, referred := 0, false
	for slot, imported := range info.imports {
		if imported != name {
			continue
		}
		for _, x := range d.XrefsTo(slot, 0) {
			switch {
			case strings.HasPrefix(d.Insns[x.From].Text, "call"):
				if !called || x.From < use {
					use, called = x.From, true
				}
			case !referred || x.From < other:
				other, referred = x.From, true
			}
		}
	}
	if called {
		return use, true
	}
	return other, referred
}

// errBytePattern explains the syntax of a byte search.
var errBytePattern = errors.New(`byte pattern: use pairs of hex digits or ??, as in "hex:0f 05"`)

// parsePattern reads the bytes after "hex:"; -1 matches any byte.
func parsePattern(s string) ([]int16, error) {
	s = strings.Join(strings.Fields(s), "")
	if len(s)%2 != 0 {
		return nil, errBytePattern
	}
	pattern := make([]int16, len(s)/2)
	for i := range pattern {
		pair := s[2*i : 2*i+2]
		if pair == "??" {
			pattern[i] = -1
			continue
		}
		b, err := hex.DecodeString(pair)
		if err != nil {
			return nil, errBytePattern
		}
		pattern[i] = int16(b[0])
	}
	return pattern, nil
}

// cancelStride is how many instructions are searched between context checks.
const cancelStride = 4096

// Search returns the indexes of up to limit instructions matching query, and
// whether more match. A query is text whose words must all occur, in order and
// ignoring case, in Insn.Text. After "hex:" it is a byte pattern, in which "??"
// is any byte; a match may span adjacent instructions and counts for the one it
// starts in. A blank query or pattern matches nothing. It fails for a malformed
// pattern and when ctx is done.
func (d *Disassembly) Search(ctx context.Context, query string, limit int) (hits []int, more bool, err error) {
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	query = strings.ToLower(strings.TrimSpace(query))
	// add records a hit and reports whether there is room for no other.
	add := func(i int) bool {
		if len(hits) == limit {
			more = true
		} else {
			hits = append(hits, i)
		}
		return more
	}
	if rest, ok := strings.CutPrefix(query, "hex:"); ok {
		err = d.searchBytes(ctx, rest, add)
	} else {
		err = d.searchText(ctx, strings.Fields(query), add)
	}
	if err != nil {
		return nil, false, err
	}
	return hits, more, nil
}

func (d *Disassembly) searchText(ctx context.Context, words []string, add func(int) bool) error {
	if len(words) == 0 {
		return nil
	}
next:
	for i := range d.Insns {
		if i%cancelStride == 0 && ctx.Err() != nil {
			return ctx.Err()
		}
		text := strings.ToLower(d.Insns[i].Text)
		for _, w := range words {
			at := strings.Index(text, w)
			if at < 0 {
				continue next
			}
			text = text[at+len(w):]
		}
		if add(i) {
			break
		}
	}
	return nil
}

// searchBytes matches one run of adjacent instructions at a time.
func (d *Disassembly) searchBytes(ctx context.Context, rest string, add func(int) bool) error {
	pattern, err := parsePattern(rest)
	if err != nil || len(pattern) == 0 {
		return err
	}
	var code bytes.Buffer
	var starts []int // offset in code of each instruction of the run
	for first := 0; first < len(d.Insns); {
		code.Reset()
		starts = starts[:0]
		end := first
		for ; end < len(d.Insns); end++ {
			in := &d.Insns[end]
			if end > first {
				prev := &d.Insns[end-1]
				if in.Section != prev.Section || in.Addr != prev.Addr+uint64(prev.Size) {
					break
				}
			}
			if end%cancelStride == 0 && ctx.Err() != nil {
				return ctx.Err()
			}
			starts = append(starts, code.Len())
			for word := range strings.SplitSeq(in.Opcodes, " ") {
				b, _ := hex.DecodeString(word) // objdump prints only hex here
				code.Write(b)
			}
		}
		b := code.Bytes()
		for n, at := range starts {
			if n%cancelStride == 0 && ctx.Err() != nil {
				return ctx.Err()
			}
			next := len(b)
			if n+1 < len(starts) {
				next = starts[n+1]
			}
			for ; at < next && at+len(pattern) <= len(b); at++ {
				if matches(b[at:], pattern) {
					if add(first + n) {
						return nil
					}
					break
				}
			}
		}
		first = end
	}
	return nil
}

func matches(b []byte, pattern []int16) bool {
	for i, want := range pattern {
		if want >= 0 && b[i] != byte(want) {
			return false
		}
	}
	return true
}
