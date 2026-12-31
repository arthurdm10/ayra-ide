package lang

import (
	"slices"
	"strings"
)

// regBits is a set of the registers that syscall overwrites.
type regBits uint8

const (
	rcxBit regBits = 1 << iota
	r11Bit
)

// clobber says which registers may hold what syscall put there, and how far that
// is certain: a regBits set for each of the three kinds below.
type clobber uint8

const (
	// localClobber: the system call may not return, so only the code written
	// right after it is known to run with these registers.
	localClobber clobber = 1
	// firmClobber: the system call returns.
	firmClobber clobber = 1 << 2
	// mergedClobber: as firmClobber, but a place where paths join came after it.
	// The next conditional jump may tell those paths apart, so these end there.
	mergedClobber clobber = 1 << 4
)

// of returns k for the registers regs.
func (k clobber) of(regs regBits) clobber { return k * clobber(regs) }

// regs returns the registers in c, of any kind.
func (c clobber) regs() regBits { return regBits(c|c>>2|c>>4) & (rcxBit | r11Bit) }

type nodeKind uint8

const (
	nodeInstruction nodeKind = iota
	nodeLabel
	// nodeOpaque stands for what may do anything: a macro, an include, a
	// conditional, a section change. Nothing is known after it.
	nodeOpaque
)

// flowNode is one step of the code as BeginnerMistakes follows it. Each goes on
// to the next one if falls, and to target if it has one.
type flowNode struct {
	mnem, operands string
	line, col      int32
	target         int32   // the label node a jump goes to, or -1
	gen            clobber // what a syscall leaves behind
	kind           nodeKind
	falls          bool
	rep            bool // a repeat prefix, which counts in rcx
	merged         bool // a label that paths join at
	used           bool // reads and writes are set
	unsure         bool // assembled no or several times
	reads, writes  regBits
}

type jumpRef struct {
	from int
	name string
}

// flowGraph is the code of one source. Jumps and labels are matched by name,
// which only holds for those written in it: what is not found, is not followed.
type flowGraph struct {
	rules    dialect
	att      bool
	nodes    []flowNode
	labels   map[string]int       // by scoped name; -1 if defined twice
	backward map[string]int       // the last numeric label of each number
	forward  map[string][]jumpRef // jumps to the next one
	jumps    []jumpRef
	entered  map[string]bool // labels that are reached in ways the graph lacks
	parent   string          // the label that local names belong to
}

// newFlowGraph starts a graph with room for size nodes.
func newFlowGraph(rules dialect, att bool, size int) *flowGraph {
	return &flowGraph{
		rules: rules, att: att, nodes: make([]flowNode, 0, size),
		labels: map[string]int{}, backward: map[string]int{}, forward: map[string][]jumpRef{},
		entered: map[string]bool{"_start": true, "main": true},
	}
}

func (g *flowGraph) add(n flowNode) int {
	n.target = -1
	g.nodes = append(g.nodes, n)
	return len(g.nodes) - 1
}

// opaque adds what cannot be followed. It may also define numeric labels.
func (g *flowGraph) opaque() {
	g.add(flowNode{kind: nodeOpaque, falls: true})
	clear(g.backward)
	clear(g.forward)
}

// key is the name that the label name has in the whole source.
func (g *flowGraph) key(name string) string {
	if isLocalName(name) && !strings.HasPrefix(name, "..@") {
		return localScope(g.rules, g.parent) + name
	}
	return name
}

// label adds the labels of one statement, names with their ':'. A sure label is
// one that is assembled and written in a code section, so a jump can go to it.
func (g *flowGraph) label(names string, sure bool) {
	node := g.add(flowNode{kind: nodeLabel, falls: true, merged: !sure})
	for name := range strings.SplitSeq(names, ":") {
		name = strings.TrimSpace(name)
		switch {
		case name == "":
		case isNumber(name):
			if !sure {
				continue
			}
			g.backward[name] = node
			for _, j := range g.forward[name] {
				g.nodes[j.from].target = int32(node)
			}
			delete(g.forward, name)
		default:
			key := g.key(name)
			if !isLocalName(name) {
				g.parent = name
			}
			if !sure {
				continue
			}
			if _, twice := g.labels[key]; twice {
				g.labels[key] = -1
			} else {
				g.labels[key] = node
			}
		}
	}
}

// jump notes where the jump at node from goes, if operand names a label.
func (g *flowGraph) jump(from int, operand string) {
	for _, size := range []string{"short ", "near "} {
		if len(operand) > len(size) && strings.EqualFold(operand[:len(size)], size) {
			operand = strings.TrimSpace(operand[len(size):])
		}
	}
	// "1b" and "1f" are the numeric labels around the jump, in GAS only.
	if n := len(operand) - 1; g.rules == dialectGAS && n > 0 && isNumber(operand[:n]) {
		switch name := operand[:n]; operand[n] {
		case 'b':
			if to, ok := g.backward[name]; ok {
				g.nodes[from].target = int32(to)
			}
		case 'f':
			g.forward[name] = append(g.forward[name], jumpRef{from, name})
		}
		return
	}
	g.jumps = append(g.jumps, jumpRef{from, g.key(operand)})
}

// link matches jumps to labels and marks the labels that paths join at.
func (g *flowGraph) link() {
	for _, j := range g.jumps {
		if to, ok := g.labels[j.name]; ok {
			g.nodes[j.from].target = int32(to)
		}
	}
	ways := make([]uint8, len(g.nodes)) // into each node, counted up to two
	count := func(i int) {
		if i >= 0 && i < len(ways) && ways[i] < 2 {
			ways[i]++
		}
	}
	for i, n := range g.nodes {
		count(int(n.target))
		if n.falls {
			count(i + 1)
		}
	}
	for name := range g.entered {
		if to, ok := g.labels[name]; ok {
			count(to)
		}
	}
	for i := range g.nodes {
		if ways[i] > 1 {
			g.nodes[i].merged = true
		}
	}
}

// after returns what node n leaves of in.
func (g *flowGraph) after(n *flowNode, in clobber) clobber {
	const both = rcxBit | r11Bit
	switch n.kind {
	case nodeOpaque:
		return 0
	case nodeLabel:
		in &^= localClobber.of(both)
		if n.merged {
			firm := in & firmClobber.of(both)
			in = in&^firm | firm*(mergedClobber/firmClobber)
		}
		return in
	}
	switch n.mnem {
	case "syscall":
		return n.gen
	case "call", "callq", "int":
		return 0
	}
	g.use(n)
	regs := n.reads | n.writes
	in &^= localClobber.of(regs) | firmClobber.of(regs) | mergedClobber.of(regs)
	if isConditionalJump(n.mnem) {
		in &^= mergedClobber.of(both)
	}
	return in
}

// clobberedReads carries what each syscall overwrites along the code, and
// returns the nodes that read it, in order. A node's set of registers only grows
// and has six bits, so each is visited a few times at most.
func (g *flowGraph) clobberedReads() []*flowNode {
	if !slices.ContainsFunc(g.nodes, func(n flowNode) bool { return n.gen != 0 }) {
		return nil
	}
	g.link()
	in := make([]clobber, len(g.nodes))
	var work []int
	push := func(i int, c clobber) {
		if i >= 0 && i < len(in) && c&^in[i] != 0 {
			in[i] |= c
			work = append(work, i)
		}
	}
	leave := func(i int) {
		n := &g.nodes[i]
		out := g.after(n, in[i])
		if n.falls {
			push(i+1, out)
		}
		push(int(n.target), out)
	}
	for i, n := range g.nodes {
		if n.gen != 0 {
			leave(i)
		}
	}
	for len(work) > 0 {
		i := work[len(work)-1]
		work = work[:len(work)-1]
		leave(i)
	}
	var out []*flowNode
	for i := range g.nodes {
		if n := &g.nodes[i]; n.kind == nodeInstruction && in[i] != 0 {
			g.use(n)
			if in[i].regs()&n.reads != 0 {
				out = append(out, n)
			}
		}
	}
	return slices.Clip(out)
}

// use fills in which of rcx and r11 n reads and which it overwrites.
func (g *flowGraph) use(n *flowNode) {
	if n.used {
		return
	}
	n.used = true
	if n.rep || isImplicitRCXRead(n.mnem) {
		n.reads, n.writes = rcxBit, rcxBit
	}
	if n.mnem == "cpuid" || n.mnem == "rdtscp" {
		n.writes |= rcxBit
		return
	}
	ops := splitOperands(n.operands, g.rules)
	if len(ops) == 0 || len(ops) == 2 && isZeroingIdiomatic(n.mnem, ops[0], ops[1], g.att) {
		if len(ops) == 2 {
			reg, _ := exactRegOperand(ops[0])
			n.writes |= bitOf(reg)
		}
		return
	}
	dst := 0
	if g.att {
		dst = len(ops) - 1
	}
	// A write of cl alone counts: what is read next is most likely that.
	reg, isReg := exactRegOperand(ops[dst])
	pureWrite := isReg && onlyWrites(n.mnem, ops, g.att)
	if pureWrite {
		n.writes |= bitOf(reg)
	}
	for i, op := range ops {
		if !pureWrite || i != dst {
			n.reads |= regsInOperand(op, g.rules)
		}
	}
}

// bitOf returns the bit of the register that name is a part of, or 0.
func bitOf(name string) regBits {
	info, ok := LookupRegister(name)
	switch {
	case !ok:
	case info.Parent == "rcx":
		return rcxBit
	case info.Parent == "r11":
		return r11Bit
	}
	return 0
}

func regsInOperand(op string, rules dialect) regBits {
	var out regBits
	runes := []rune(op)
	for _, t := range tokenize(rules, op) {
		if t.Kind == TokenRegister {
			out |= bitOf(string(runes[t.Start:t.End]))
		}
	}
	return out
}

func isNumber(s string) bool {
	return s != "" && strings.Trim(s, "0123456789") == ""
}

func isConditionalJump(mnem string) bool {
	return strings.HasPrefix(mnem, "j") && !strings.HasPrefix(mnem, "jmp") || strings.HasPrefix(mnem, "loop")
}

// fallsThrough reports whether the code written after mnem can run after it.
func fallsThrough(mnem string) bool {
	switch mnem {
	case "ret", "retq", "retf", "lret", "iret", "iretd", "iretq", "sysret", "sysexit", "sysenter",
		"ljmp", "hlt", "ud2", "bnd", "notrack": // the last two prefix a jump
		return false
	}
	return !strings.HasPrefix(mnem, "jmp")
}
