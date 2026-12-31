package debug

import (
	"encoding/binary"
	"fmt"
	"strconv"
	"strings"
	"unicode"
)

const (
	telescopeMaxDepth  = 2
	telescopeMinASCII  = 3
	telescopeMaxASCII  = 32
	telescopeReadBytes = telescopeMaxASCII + 1 // one more tells whether the text goes on
)

// ClassifyPointer names the kind of mapping addr falls in, from the
// /proc/<pid>/maps permissions and path: "code", "stack", "heap", "rodata",
// "data", "vdso" or "mapped". It returns "" when addr is in no mapping, which
// is how plain integers are told apart from pointers.
func ClassifyPointer(addr uint64, maps []ProcMap) string {
	m, ok := findMapping(maps, addr)
	if !ok {
		return ""
	}
	switch m.Path {
	case "[stack]":
		return "stack"
	case "[heap]":
		return "heap"
	case "[vdso]", "[vvar]", "[vsyscall]":
		return "vdso"
	}
	hasR := strings.ContainsRune(m.Perms, 'r')
	hasW := strings.ContainsRune(m.Perms, 'w')
	hasX := strings.ContainsRune(m.Perms, 'x')
	switch {
	case hasX:
		return "code"
	case hasR && hasW:
		return "data"
	case hasR:
		return "rodata"
	default:
		return "mapped"
	}
}

// ExtractASCIIPreview returns the leading run of printable ASCII in data, up to
// 32 bytes, or "" when the run is shorter than 3 bytes. The run ends at the
// first NUL or other non-printable byte, so "Hello\n" previews as "Hello".
func ExtractASCIIPreview(data []byte) string {
	n := min(len(data), telescopeMaxASCII)
	i := 0
	for i < n && data[i] >= 0x20 && data[i] <= 0x7e {
		i++
	}
	if i < telescopeMinASCII {
		return ""
	}
	return string(data[:i])
}

// TelescopePointer classifies addr against maps and follows readable non-code
// pointers up to two hops, stopping at a cycle, a code target, an unmapped
// target or a text preview. Each hop is one dereference: chain[0] is where
// addr's pointee points. When addr points straight at text, chain holds the one
// hop for addr itself carrying the preview. read and resolve are injected so
// the walk is testable without a live process; read reports false when memory
// is unreadable and is never asked for bytes past the end of a mapping.
func TelescopePointer(
	addr uint64,
	maps []ProcMap,
	read func(addr uint64, n int) ([]byte, bool),
	resolve func(addr uint64) string,
) (string, []TelescopeHop) {
	class := ClassifyPointer(addr, maps)
	if class == "" || class == "code" || read == nil {
		return class, nil
	}
	if resolve == nil {
		resolve = func(uint64) string { return "" }
	}
	readAt := func(a uint64) ([]byte, bool) {
		n := telescopeReadBytes
		if m, ok := findMapping(maps, a); ok {
			n = int(min(uint64(n), m.End-a))
		}
		data, ok := read(a, n)
		return data, ok && len(data) >= 8
	}
	// A leading qword that is itself a mapped address is a pointer, however
	// printable its low bytes (0x402041 reads as "A @").
	text := func(data []byte) (s string, cut bool) {
		if ClassifyPointer(binary.LittleEndian.Uint64(data), maps) != "" {
			return "", false
		}
		s = ExtractASCIIPreview(data)
		return s, s != "" && len(s) < len(data) && data[len(s)] != 0
	}

	visited := map[uint64]bool{addr: true}
	var chain []TelescopeHop
	cur := addr
	for range telescopeMaxDepth {
		data, ok := readAt(cur)
		if !ok {
			break
		}
		if s, cut := text(data); s != "" {
			chain = append(chain, TelescopeHop{Address: cur, Class: ClassifyPointer(cur, maps), Symbol: resolve(cur), ASCII: s, Cut: cut})
			break
		}
		next := binary.LittleEndian.Uint64(data[:8])
		nextClass := ClassifyPointer(next, maps)
		if nextClass == "" || visited[next] {
			break
		}
		visited[next] = true
		hop := TelescopeHop{Address: next, Class: nextClass, Symbol: resolve(next)}
		if nextClass != "code" {
			if target, ok := readAt(next); ok {
				hop.ASCII, hop.Cut = text(target)
			}
		}
		chain = append(chain, hop)
		if nextClass == "code" || hop.ASCII != "" {
			break
		}
		cur = next
	}
	return class, chain
}

// TelescopeText renders the slot's pointer class and dereference chain for the
// stack panel and text export, e.g. ` [data] → 0x402000 <greeting> "hello"`,
// with a leading space so it appends to a row. It is "" for a value that is not
// a pointer into a mapped region. A hop at the slot's own value (text the slot
// points straight at) shows only its preview.
func (s StackSlot) TelescopeText() string {
	if s.Class == "" {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, " [%s]", s.Class)
	for _, hop := range s.Chain {
		b.WriteString(" →")
		if hop.Address != s.Value {
			fmt.Fprintf(&b, " 0x%x", hop.Address)
			if hop.Symbol != "" {
				fmt.Fprintf(&b, " <%s>", hop.Symbol)
			}
		}
		if hop.ASCII != "" {
			fmt.Fprintf(&b, " %q", hop.ASCII)
		}
	}
	return b.String()
}

// PointerText renders all that is known of what the register points at, e.g.
// `<ptr> [data] → 0x402000 <greeting> "hello"…`, where the last mark says that
// the text goes on. It is "" for a value that is no pointer.
func (r RegisterEntry) PointerText() string {
	var parts []string
	if r.Symbol != "" {
		parts = append(parts, symbolText(r.Symbol))
	}
	if r.Class != "" {
		parts = append(parts, "["+r.Class+"]")
	}
	for _, hop := range r.Chain {
		parts = append(parts, "→")
		if hop.Address != r.Value {
			parts = append(parts, fmt.Sprintf("0x%x", hop.Address))
			if hop.Symbol != "" {
				parts = append(parts, symbolText(hop.Symbol))
			}
		}
		if hop.ASCII != "" {
			parts = append(parts, hop.text())
		}
	}
	return strings.Join(parts, " ")
}

// PointerPreview is the part of PointerText that says most in little room: the
// text the register points at, else the symbol, else the class.
func (r RegisterEntry) PointerPreview() string {
	switch {
	case len(r.Chain) > 0 && r.Chain[0].ASCII != "" && r.Chain[0].Address == r.Value:
		return r.Chain[0].text()
	case r.Symbol != "":
		return symbolText(r.Symbol)
	case r.Class != "":
		return "[" + r.Class + "]"
	}
	return ""
}

// symbolText returns name in angle brackets. A name comes from the program's
// file, which can put anything in it.
func symbolText(name string) string {
	const longest = 64
	end := ""
	if len(name) > longest {
		name, end = name[:longest], "…"
	}
	return "<" + strings.Map(func(r rune) rune {
		if unicode.IsPrint(r) {
			return r
		}
		return '?'
	}, strings.ToValidUTF8(name, "")) + end + ">"
}

func (h TelescopeHop) text() string {
	text := strconv.Quote(h.ASCII)
	if h.Cut {
		text += "…"
	}
	return text
}

// stopMemory returns a reader for the memory of one stop, which asks read for
// each address once, or again when more bytes are wanted. known holds the bytes
// at base that were read already.
func stopMemory(base uint64, known []byte, read func(addr uint64, n int) ([]byte, error)) func(addr uint64, n int) ([]byte, bool) {
	type answer struct {
		asked int
		data  []byte // nil when nothing could be read
	}
	memo := make(map[uint64]answer)
	return func(addr uint64, n int) ([]byte, bool) {
		if off := addr - base; off < uint64(len(known)) && n <= len(known)-int(off) {
			return known[off : int(off)+n], true
		}
		a, seen := memo[addr]
		if !seen || a.data != nil && a.asked < n {
			data, err := read(addr, n)
			if err != nil {
				data = nil
			}
			a = answer{n, data}
			memo[addr] = a
		}
		return a.data[:min(n, len(a.data))], a.data != nil
	}
}
