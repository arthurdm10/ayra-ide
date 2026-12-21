package main

import (
	"bytes"
	"cmp"
	"encoding/csv"
	"errors"
	"fmt"
	"go/format"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/arch/x86/x86csv"
	"golang.org/x/arch/x86/xeddata"
)

const maxFormsPerMnemonic = 12

// unusualMnemonics matches the explicit Milestone 5 unusual-instruction set:
// system transitions, CPU feature/entropy/time queries, traps, software
// interrupts/returns, privileged control, port I/O, and VMX instructions.
var unusualMnemonics = map[string]bool{
	"syscall": true, "sysret": true, "sysenter": true, "sysexit": true,
	"cpuid": true, "rdtsc": true, "rdtscp": true, "rdrand": true, "rdseed": true,
	"ud2": true,
	"int": true, "int3": true, "into": true, "iret": true, "iretq": true,
	"hlt": true, "cli": true, "sti": true,
	"in": true, "insb": true, "insw": true, "insd": true,
	"out": true, "outsb": true, "outsw": true, "outsd": true,
	"lgdt": true, "lidt": true, "lldt": true, "ltr": true,
	"sgdt": true, "sidt": true, "sldt": true, "str": true,
	"lmsw": true, "smsw": true, "invlpg": true, "invpcid": true,
	"rdmsr": true, "wrmsr": true, "rdpmc": true, "wbinvd": true, "invd": true,
	"swapgs": true, "clts": true, "xsetbv": true,
	"vmcall": true, "vmlaunch": true, "vmresume": true,
	"vmxon": true, "vmxoff": true, "vmread": true, "vmwrite": true,
	"vmptrld": true, "vmptrst": true, "vmclear": true,
	"vmfunc": true, "invept": true, "invvpid": true,
}

// forbiddenATTAliases rejects AT&T forms known to be invalid in GAS x86-64.
var forbiddenATTAliases = map[string]bool{
	"nopq": true, "retl": true, "syscallq": true,
	"btb": true, "bswapw": true, "leab": true,
	"pushb": true, "popb": true, "cmoveb": true, "bswapb": true,
}

type accumEntry struct {
	mnemonic   string
	intelForms []string
	attForms   []string
	intelSeen  map[string]bool
	attSeen    map[string]bool
	cpuidSet   map[string]bool
	cpl        uint8
	xedFlags   string
}

func getOrCreate(m map[string]*accumEntry, mnem string) *accumEntry {
	e := m[mnem]
	if e == nil {
		e = &accumEntry{
			mnemonic:  mnem,
			intelSeen: make(map[string]bool),
			attSeen:   make(map[string]bool),
			cpuidSet:  make(map[string]bool),
			cpl:       3,
		}
		m[mnem] = e
	}
	return e
}

func (e *accumEntry) addIntelForm(form string) {
	form = cleanForm(form)
	if form == "" || e.intelSeen[form] {
		return
	}
	e.intelSeen[form] = true
	e.intelForms = append(e.intelForms, form)
}

func (e *accumEntry) addATTForm(form string) {
	form = cleanForm(form)
	if form == "" || e.attSeen[form] {
		return
	}
	e.attSeen[form] = true
	e.attForms = append(e.attForms, form)
}

func (e *accumEntry) addCPUID(tag string) {
	tag = strings.TrimSpace(tag)
	if tag == "" || tag == "N.E." || tag == "-" {
		return
	}
	e.cpuidSet[tag] = true
}

func cleanForm(s string) string {
	s = strings.TrimSpace(s)
	return strings.Join(strings.Fields(s), " ")
}

// Generate reads pinned x86.v0.2.csv, x86.csv, and Intel XED data from dataDir
// and returns formatted, byte-deterministic Go source for isa_table_gen.go.
func Generate(dataDir string) ([]byte, error) {
	entries := make(map[string]*accumEntry, 1024)
	attAliases := make(map[string]string, 256)

	if err := readX86V02CSV(filepath.Join(dataDir, "x86.v0.2.csv"), entries, attAliases); err != nil {
		return nil, fmt.Errorf("read x86.v0.2.csv: %w", err)
	}
	if err := readX86LegacyCSV(filepath.Join(dataDir, "x86.csv"), entries, attAliases); err != nil {
		return nil, fmt.Errorf("read x86.csv: %w", err)
	}
	if err := readXEDExtensions(filepath.Join(dataDir, "xed"), entries); err != nil {
		return nil, fmt.Errorf("read xed extensions: %w", err)
	}

	// Ensure canonical aliases never map to themselves or forbidden forms.
	for alias, canon := range attAliases {
		if alias == canon || forbiddenATTAliases[alias] {
			delete(attAliases, alias)
			continue
		}
		if _, ok := entries[canon]; !ok {
			delete(attAliases, alias)
		}
	}

	return renderGoSource(entries, attAliases)
}

func readX86V02CSV(path string, entries map[string]*accumEntry, attAliases map[string]string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()

	r := x86csv.NewReader(f)
	for {
		inst, err := r.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		if inst.Mode64 == "I" || inst.HasTag("pseudo") || inst.HasTag("pseudo64") {
			continue
		}
		mnem := normalizeMnemonic(inst.IntelOpcode())
		if mnem == "" {
			continue
		}
		e := getOrCreate(entries, mnem)
		e.addIntelForm(inst.Intel)
		e.addATTForm(inst.GNU)
		for tag := range strings.SplitSeq(inst.CPUID, ",") {
			e.addCPUID(tag)
		}
		gnuOp := normalizeMnemonic(inst.GNUOpcode())
		if gnuOp != "" && gnuOp != mnem && !forbiddenATTAliases[gnuOp] {
			if _, exists := entries[gnuOp]; !exists {
				attAliases[gnuOp] = mnem
			}
		}
	}
	return nil
}

func readX86LegacyCSV(path string, entries map[string]*accumEntry, attAliases map[string]string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()

	cr := csv.NewReader(f)
	cr.Comment = '#'
	cr.FieldsPerRecord = -1
	for {
		rec, err := cr.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		if len(rec) < 6 {
			continue
		}
		intel, valid64, cpuid, tags := rec[0], rec[3], rec[4], rec[5]
		if valid64 == "I" || hasCSVTag(tags, "pseudo") || hasCSVTag(tags, "pseudo64") {
			continue
		}
		mnem := normalizeMnemonic(firstWord(intel))
		if mnem == "" {
			continue
		}
		e := getOrCreate(entries, mnem)
		e.addIntelForm(intel)
		for tag := range strings.SplitSeq(cpuid, ",") {
			e.addCPUID(tag)
		}
	}
	return nil
}

func readXEDExtensions(xedDir string, entries map[string]*accumEntry) error {
	extPath := filepath.Join(xedDir, "xed-extensions.txt")
	if _, err := os.Stat(extPath); err != nil {
		return err
	}
	db, err := xeddata.NewDatabase(xedDir)
	if err != nil {
		return fmt.Errorf("open xed db: %w", err)
	}
	f, err := os.Open(extPath)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()

	objs, err := xeddata.NewReader(f).ReadAll()
	if err != nil {
		return fmt.Errorf("read xed objects: %w", err)
	}
	for _, obj := range objs {
		if strings.EqualFold(obj.RealOpcode, "N") {
			continue
		}
		mnem := normalizeMnemonic(cmp.Or(obj.DisasmIntel, obj.Disasm, strings.ToLower(obj.Iclass)))
		if mnem == "" {
			continue
		}
		existed := entries[mnem] != nil
		e := getOrCreate(entries, mnem)
		if !existed || len(e.cpuidSet) > 0 {
			if obj.ISASet != "" {
				e.addCPUID(obj.ISASet)
			}
			if obj.Extension != "" {
				e.addCPUID(obj.Extension)
			}
		}
		if obj.CPL != "" {
			if cpl, err := strconv.Atoi(strings.TrimSpace(obj.CPL)); err == nil && cpl >= 0 && cpl <= 3 {
				if uint8(cpl) < e.cpl {
					e.cpl = uint8(cpl)
				}
			}
		}
		if e.xedFlags == "" && obj.Flags != "" {
			e.xedFlags = cleanForm(obj.Flags)
		}
		for _, inst := range obj.Insts {
			if form := xedInstToIntelForm(db, mnem, inst); form != "" {
				e.addIntelForm(form)
			}
		}
	}
	return nil
}

func xedInstToIntelForm(db *xeddata.Database, mnem string, inst *xeddata.Inst) string {
	fields := strings.Fields(inst.Operands)
	var ops []string
	for _, tok := range fields {
		op, err := xeddata.NewOperand(db, tok)
		if err != nil {
			continue
		}
		if !op.IsVisible() {
			continue
		}
		ops = append(ops, formatXEDOperand(op))
	}
	base := strings.ToUpper(mnem)
	if len(ops) == 0 {
		return base
	}
	return base + " " + strings.Join(ops, ", ")
}

func formatXEDOperand(op *xeddata.Operand) string {
	lhs := op.NameLHS()
	name := lhs
	if op.NonterminalName() {
		name = op.NameRHS()
	}
	switch {
	case strings.Contains(name, "ZMM"):
		return "zmm"
	case strings.Contains(name, "YMM"):
		return "ymm"
	case strings.Contains(name, "XMM"):
		return "xmm"
	case strings.Contains(name, "MASK"):
		return "k"
	case strings.Contains(name, "GPR64"):
		return "r64"
	case strings.Contains(name, "GPR32"):
		return "r32"
	case strings.Contains(name, "GPR16"):
		return "r16"
	case strings.Contains(name, "GPR8"):
		return "r8"
	case strings.Contains(name, "GPR"):
		return "r"
	case strings.Contains(lhs, "MEM"):
		switch op.Width {
		case "z", "zu32", "zu64", "zf32", "zf64", "zf16", "zi32", "zi64", "zbf16":
			return "m512"
		case "qq":
			return "m256"
		case "dq":
			return "m128"
		case "q":
			return "m64"
		case "d":
			return "m32"
		case "w":
			return "m16"
		case "b":
			return "m8"
		default:
			return "m"
		}
	case strings.HasPrefix(lhs, "IMM"):
		if op.Width == "b" {
			return "imm8"
		}
		if op.Width == "w" {
			return "imm16"
		}
		if op.Width == "d" {
			return "imm32"
		}
		if op.Width == "q" {
			return "imm64"
		}
		return "imm"
	case strings.HasPrefix(lhs, "RELBR"):
		return "rel"
	default:
		return strings.ToLower(strings.TrimSuffix(name, "()"))
	}
}

func classifyCategory(mnem string, cpuid []string, cpl uint8) string {
	if cpl == 0 {
		return "SYSTEM"
	}
	for _, c := range cpuid {
		u := strings.ToUpper(c)
		switch {
		case strings.Contains(u, "APX"):
			return "APX"
		case strings.Contains(u, "VMX") || strings.Contains(u, "VTX") || strings.Contains(u, "VMFUNC"):
			return "VMX"
		case strings.Contains(u, "AVX512"):
			return "AVX512"
		case strings.Contains(u, "SHA"):
			return "SHA"
		case strings.Contains(u, "AES"):
			return "AES"
		case strings.Contains(u, "AVX2"):
			return "AVX2"
		case strings.Contains(u, "AVX"):
			return "AVX"
		case strings.Contains(u, "SSE"):
			return "SSE"
		}
	}
	switch mnem {
	case "in", "insb", "insw", "insd", "out", "outsb", "outsw", "outsd":
		return "IO"
	case "syscall", "sysret", "sysenter", "sysexit", "cpuid", "rdtsc", "rdtscp", "rdrand", "rdseed", "ud2", "int", "int3", "into", "iret", "iretq":
		return "SYSTEM"
	}
	return "BASE"
}

func renderGoSource(entries map[string]*accumEntry, attAliases map[string]string) ([]byte, error) {
	var buf bytes.Buffer
	buf.WriteString("// Code generated by internal/lang/gen; DO NOT EDIT.\n\n")
	buf.WriteString("package lang\n\n")

	keys := slices.Sorted(maps.Keys(entries))

	buf.WriteString("var isaTable = map[string]ISAEntry{\n")
	for _, k := range keys {
		e := entries[k]
		cpuid := slices.Sorted(maps.Keys(e.cpuidSet))
		intel := selectTopForms(e.intelForms, maxFormsPerMnemonic)
		att := selectTopForms(e.attForms, maxFormsPerMnemonic)
		unusual := e.cpl == 0 || unusualMnemonics[k]
		cat := classifyCategory(k, cpuid, e.cpl)

		fmt.Fprintf(&buf, "\t%q: {\n", k)
		fmt.Fprintf(&buf, "\t\tMnemonic: %q,\n", k)
		if len(intel) > 0 {
			fmt.Fprintf(&buf, "\t\tIntelForms: %#v,\n", intel)
		}
		if len(att) > 0 {
			fmt.Fprintf(&buf, "\t\tATTForms: %#v,\n", att)
		}
		if len(cpuid) > 0 {
			fmt.Fprintf(&buf, "\t\tCPUID: %#v,\n", cpuid)
		}
		fmt.Fprintf(&buf, "\t\tCategory: %q,\n", cat)
		fmt.Fprintf(&buf, "\t\tCPL: %d,\n", e.cpl)
		if e.xedFlags != "" {
			fmt.Fprintf(&buf, "\t\tXEDFlags: %q,\n", e.xedFlags)
		}
		if unusual {
			buf.WriteString("\t\tUnusual: true,\n")
		}
		buf.WriteString("\t},\n")
	}
	buf.WriteString("}\n\n")

	buf.WriteString("var attAliasToCanonical = map[string]string{\n")
	for _, a := range slices.Sorted(maps.Keys(attAliases)) {
		fmt.Fprintf(&buf, "\t%q: %q,\n", a, attAliases[a])
	}
	buf.WriteString("}\n\n")

	buf.WriteString("var sortedMnemonics = []string{\n")
	for _, k := range keys {
		fmt.Fprintf(&buf, "\t%q,\n", k)
	}
	buf.WriteString("}\n")

	formatted, err := format.Source(buf.Bytes())
	if err != nil {
		return nil, fmt.Errorf("gofmt generated source: %w\n%s", err, buf.Bytes())
	}
	return formatted, nil
}

func selectTopForms(forms []string, limit int) []string {
	if len(forms) == 0 {
		return nil
	}
	isSpecial := func(f string) bool {
		return strings.Contains(f, "CR0") ||
			strings.Contains(f, "DR0") ||
			strings.Contains(f, "TR0") ||
			strings.Contains(f, "Sreg") ||
			strings.Contains(f, "moffs")
	}
	out := slices.Clone(forms)
	slices.SortFunc(out, func(a, b string) int {
		aSpec := isSpecial(a)
		bSpec := isSpecial(b)
		if aSpec != bSpec {
			if aSpec {
				return 1
			}
			return -1
		}
		a64 := strings.Contains(a, "64") || strings.Contains(a, "zmm")
		b64 := strings.Contains(b, "64") || strings.Contains(b, "zmm")
		if a64 != b64 {
			if a64 {
				return -1
			}
			return 1
		}
		return cmp.Compare(a, b)
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}

func normalizeMnemonic(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "" {
		return ""
	}
	// Strip trailing operand hints or punctuation from CSV opcodes.
	if i := strings.IndexAny(s, " /\t*"); i >= 0 {
		s = s[:i]
	}
	for _, r := range s {
		if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '_' {
			return ""
		}
	}
	return s
}

func firstWord(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, ' '); i >= 0 {
		return s[:i]
	}
	return s
}

func hasCSVTag(tags, target string) bool {
	return slices.Contains(strings.Split(tags, ","), target)
}
