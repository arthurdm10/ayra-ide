package lang

import (
	"fmt"
	"regexp"
	"strings"
)

// itemBytes has the size of one item of each directive that defines or, in NASM,
// reserves data.
var itemBytes = map[string]int{
	"db": 1, "dw": 2, "dd": 4, "dq": 8, "dt": 10, "do": 16, "ddq": 16, "dy": 32, "dz": 64,
	"resb": 1, "resw": 2, "resd": 4, "resq": 8, "rest": 10, "reso": 16, "resdq": 16, "resy": 32, "resz": 64,
	".byte": 1, ".2byte": 2, ".short": 2, ".word": 2, ".hword": 2, ".value": 2, ".4byte": 4, ".int": 4, ".long": 4,
	".8byte": 8, ".quad": 8, ".octa": 16, ".float": 4, ".single": 4, ".double": 8, ".tfloat": 10,
}

// dataItem is what follows a label.
type dataItem struct {
	bytes int    // the size of the only item there, or 0 if it is not one
	value string // as written
}

// dataPlace is the end of a section: the last label in it, with a name if nothing
// follows it yet, else with its item.
type dataPlace struct {
	name string
	item *dataItem
}

// dataLabels collects the labels of a source that stand for a single data item.
// What it cannot read ends in no such label.
type dataLabels struct {
	rules   dialect
	items   map[string]*dataItem // by label
	section string
	at      dataPlace
	left    map[string]dataPlace // the sections that at is not in
	lost    bool                 // the section is not known
}

func newDataLabels(rules dialect) *dataLabels {
	return &dataLabels{rules: rules, items: map[string]*dataItem{}, section: ".text", left: map[string]dataPlace{}}
}

// enter goes on at the end of section name, as parseSectionDirective returns it.
func (d *dataLabels) enter(name string) {
	d.left[d.section] = d.at
	name, _, _ = strings.Cut(name, ",")
	d.section, d.lost = strings.Trim(name, `"`), false
	d.at = d.left[d.section]
}

// label adds the labels of one statement, names with their ':'. They are not sure
// if they may be assembled no or several times.
func (d *dataLabels) label(names string, sure bool) {
	names = strings.TrimSuffix(strings.TrimSpace(names), ":")
	name := strings.TrimSpace(names[strings.LastIndexByte(names, ':')+1:])
	if !sure {
		d.other()
	}
	// The name of a local label in NASM depends on where it is used.
	if !sure || d.lost || d.rules == dialectNASM && isLocalName(name) {
		name = ""
	}
	d.at = dataPlace{name: name}
}

// other notes that something else follows, such as code or padding.
func (d *dataLabels) other() {
	if d.at.item != nil {
		d.at.item.bytes = 0
	}
	d.at.name = ""
}

// directive reads a statement without its labels that begins with word, in lower
// case, and is neither an instruction nor changes the section in the usual way.
func (d *dataLabels) directive(word, stmt string, sure bool) {
	// Lower case can have another length, so only the words as written are cut off.
	first := firstWord(stmt)
	args := strings.TrimSpace(stmt[len(first):])
	if itemBytes[word] == 0 && d.rules != dialectGAS {
		// NASM labels need no ':'.
		second := firstWord(args)
		next := strings.ToLower(second)
		if itemBytes[next] != 0 || next == "times" {
			d.label(first, sure)
			word, args = next, strings.TrimSpace(args[len(second):])
		}
	}
	switch word {
	case ".globl", ".global", "global", ".extern", "extern", ".type", ".size", ".local", ".hidden", ".weak",
		".equ", ".equiv", ".set", "equ", "%define", "%assign", "default", "bits", ".intel_syntax", ".att_syntax":
		return
	case ".pushsection", ".popsection", ".previous", ".subsection", "[section", "[segment", "struc", "istruc", ".struct", "absolute":
		d.other()
		for _, place := range d.left {
			if place.item != nil {
				place.item.bytes = 0
			}
		}
		clear(d.left)
		d.lost = true
		return
	}
	if d.at == (dataPlace{}) {
		return
	}
	bytes := d.single(word, args)
	switch {
	case bytes < 0:
		if name, _, constant := parseEquDirective(stmt); !constant || name == "." { // `. = . + 7` is padding
			d.other()
		}
	case d.at.item != nil || !sure:
		d.other()
	default:
		item := &dataItem{bytes: bytes, value: args}
		if d.items[d.at.name] != nil {
			item.bytes = 0 // defined twice
		}
		d.items[d.at.name] = item
		d.at = dataPlace{item: item}
	}
}

// single returns the size of what the data directive word defines with args if that
// is one item, 0 if it is not, and -1 if word is no such directive.
func (d *dataLabels) single(word, args string) int {
	size := itemBytes[word]
	switch {
	case word == ".skip" || word == ".space" || word == ".zero":
		// A size that a register has is one item: GAS does not say what is in there.
		switch n, _ := asmNumber(d.rules, args); n {
		case 1, 2, 4, 8, 16:
			return int(n)
		}
		return 0
	case size == 0:
		return -1
	case strings.HasPrefix(word, "res"):
		if n, _ := asmNumber(d.rules, args); n != 1 {
			return 0
		}
		return size
	}
	if len(splitOperands(args, d.rules)) != 1 || strings.Contains(strings.ToLower(args), "dup") {
		return 0
	}
	if i := strings.IndexAny(args, "\"'`"); i >= 0 {
		character := d.rules == dialectGAS && args[i] == '\'' || len(args) == len("'A'") && args[i] != '`'
		if !character {
			return 0
		}
	}
	return size
}

// What a load reads that is not told by its register. The mnemonics with a size in
// them are AT&T's.
var loadBytes = map[string]int{
	"movzwl": 2, "movzwq": 2, "movsw": 2, "movswl": 2, "movswq": 2,
	"movsxd": 4, "movslq": 4, "movsl": 4,
}

// The operands that are memory at a label, and only that. The groups are the size
// and the label. `mov rax, b` is a load in GAS, but the address of b in NASM.
var (
	nasmLabelRe  = regexp.MustCompile(`^(?i:(byte|word|dword|qword)\s*)?\[\s*(?i:(?:rel|abs)\s+)?\$?(` + clangSymbol + `)\s*\]$`)
	intelLabelRe = regexp.MustCompile(`^(?:(?i:(byte|word|dword|qword)(?:\s+ptr)?)\b\s*)?` +
		`(?:(` + clangSymbol + `)(?:\s*\[\s*(?i:rip)\s*\])?|\[\s*(?:(?i:rip)\s*\+\s*)?(` + clangSymbol + `)(?:\s*\+\s*(?i:rip))?\s*\])$`)
	attLabelRe = regexp.MustCompile(`^()(` + clangSymbol + `)\s*(?:\(\s*%(?i:rip)\s*\))?$`)
)

// load returns the label that the instruction n reads into a general register, and
// how many bytes it reads there. bytes is 0 for any other instruction.
func (d *dataLabels) load(n *flowNode, att bool) (label string, bytes int) {
	if n.kind != nodeInstruction || n.unsure || !strings.HasPrefix(n.mnem, "mov") {
		return "", 0
	}
	ops := splitOperands(n.operands, d.rules)
	// Registers tell where a source has the other syntax than at its end.
	if len(ops) != 2 || att != strings.Contains(n.operands, "%") {
		return "", 0
	}
	dst, src, form := ops[0], ops[1], intelLabelRe
	switch {
	case att:
		dst, src, form = ops[1], ops[0], attLabelRe
	case d.rules == dialectNASM:
		form = nasmLabelRe
	}
	name, ok := exactRegOperand(dst)
	reg, _ := LookupRegister(name)
	m := form.FindStringSubmatch(src)
	if !ok || reg.Parent[0] != 'r' || m == nil {
		return "", 0
	}
	switch n.mnem {
	case "mov", "movb", "movw", "movl", "movq", "movabs", "movabsq":
		bytes = reg.Bits / 8
	case "movzx", "movsx":
		bytes = map[string]int{"byte": 1, "word": 2, "dword": 4}[strings.ToLower(m[1])]
	default:
		bytes = loadBytes[n.mnem]
	}
	return strings.Join(m[2:], ""), bytes
}

// wideLoads reports the loads among nodes that read more than the single data item
// at their label.
func (idx *WorkspaceIndex) wideLoads(d *dataLabels, nodes []flowNode, att bool) (out []Mistake) {
	if len(d.items) == 0 {
		return nil
	}
	for i := range nodes {
		n := &nodes[i]
		label, bytes := d.load(n, att)
		item := d.items[label]
		if item == nil || item.bytes == 0 || bytes <= item.bytes ||
			idx.isMacro(label) || idx.isMacro(item.value) { // a macro may stand for anything
			continue
		}
		out = append(out, Mistake{Line: int(n.line), Col: int(n.col), Message: d.wideLoadMessage(label, bytes, item.bytes, att)})
	}
	return out
}

// wideLoadMessage names the operand size too: `movzx eax, [b]` does not assemble.
func (d *dataLabels) wideLoadMessage(label string, read, size int, att bool) string {
	length, name := "1 byte", "byte"
	if size > 1 {
		length, name = fmt.Sprintf("%d bytes", size), "word"
	}
	if d.rules == dialectGAS {
		name += " ptr"
	}
	advice := "into a 32-bit register, or with `movsxd` if it is signed"
	switch {
	case size < 4 && !att:
		advice = fmt.Sprintf("as `%s` with `movzx`, or `movsx` if it is signed", name)
	case size == 1:
		advice = "with `movzbl`, or `movsbl` if it is signed"
	case size == 2:
		advice = "with `movzwl`, or `movswl` if it is signed"
	case att:
		advice = "into a 32-bit register, or with `movslq` if it is signed"
	}
	return fmt.Sprintf("This reads %d bytes, but `%s` is %s long, so the rest comes from whatever follows it; read it %s.", read, label, length, advice)
}
