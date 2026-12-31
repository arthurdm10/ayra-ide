package lang

import (
	"fmt"
	"slices"
	"strings"
)

// LiveRegister supplies a paused debugger register value for hover tooltips.
type LiveRegister struct {
	Value     uint64
	PrevValue uint64
	Changed   bool
	PointsAt  string // what the whole register points at, "" for a plain number
}

// HoverDoc is the structured, UI-agnostic tooltip content for a hovered editor position.
type HoverDoc struct {
	Title       string   // e.g. "MOV", "EAX (32-bit of RAX)", "label: sum_loop"
	Subtitle    string   // e.g. "AT&T movq -> MOV" or "Caller-saved · Return value"
	Badges      []string // e.g. ["AVX2"], ["RING 0"], ["UNUSUAL"], ["CHANGED"]
	Summary     string   // original concise description
	Forms       []string // dialect-matched operand forms (up to 6)
	Flags       string   // affected RFLAGS summary
	LiveValue   string   // formatted live value when paused
	SyscallHint string   // e.g. "exit(rdi) — exit(int status=rdi) -> noreturn"
	DocURL      string   // external reference link-out
}

// SigHelp describes operand signature help for the instruction currently being typed.
type SigHelp struct {
	Mnemonic    string
	Forms       []string // dialect-matched operand forms (up to 6)
	ActiveParam int      // 0-based operand index based on top-level commas before caret
	Summary     string
}

// SymbolLookup resolves a workspace symbol for hover without coupling isadocs
// to WorkspaceIndex.
type SymbolLookup func(name string) (kind, location, comment, lineText string, ok bool)

type mnemonicDoc struct {
	summary string
	flags   string
	urlSlug string
}

// Original, self-written concise summaries for core x86-64 instructions.
var coreDocs = map[string]mnemonicDoc{
	"mov":     {"Copies the source operand into the destination operand.", "none", "mov"},
	"movabs":  {"Moves a 64-bit immediate or absolute memory address to/from a register.", "none", "mov"},
	"movzx":   {"Copies a narrower operand and zero-extends it into a wider register.", "none", "movzx"},
	"movsx":   {"Copies a narrower signed operand and sign-extends it into a wider register.", "none", "movsx"},
	"movsxd":  {"Sign-extends a 32-bit operand into a 64-bit general-purpose register.", "none", "movsx:movsxd"},
	"lea":     {"Computes the effective memory address and stores it without dereferencing memory.", "none", "lea"},
	"xchg":    {"Exchanges the contents of two operands; implicitly asserts LOCK for memory.", "none", "xchg"},
	"bswap":   {"Reverses the byte order of a 32-bit or 64-bit register (endian swap).", "none", "bswap"},
	"push":    {"Decrements RSP and stores the operand on the top of the stack.", "none", "push"},
	"pop":     {"Loads the value at the top of the stack into the operand and increments RSP.", "none", "pop"},
	"pushfq":  {"Pushes the 64-bit RFLAGS register onto the stack.", "none", "pushf:pushfd:pushfq"},
	"popfq":   {"Pops the top of the stack into RFLAGS (masked by privilege level).", "all non-privileged flags", "popf:popfd:popfq"},
	"enter":   {"Creates a stack frame for a nested procedure entry.", "none", "enter"},
	"leave":   {"Releases the current stack frame by restoring RSP from RBP and popping RBP.", "none", "leave"},
	"add":     {"Adds source to destination and stores the sum in destination.", "OF, SF, ZF, AF, PF, CF modified", "add"},
	"adc":     {"Adds source, destination, and the carry flag (CF).", "OF, SF, ZF, AF, PF, CF modified", "adc"},
	"sub":     {"Subtracts source from destination and stores the difference in destination.", "OF, SF, ZF, AF, PF, CF modified", "sub"},
	"sbb":     {"Subtracts source and the carry flag (CF) from destination.", "OF, SF, ZF, AF, PF, CF modified", "sbb"},
	"inc":     {"Increments the operand by 1 without modifying CF.", "OF, SF, ZF, AF, PF modified (CF unchanged)", "inc"},
	"dec":     {"Decrements the operand by 1 without modifying CF.", "OF, SF, ZF, AF, PF modified (CF unchanged)", "dec"},
	"neg":     {"Replaces the operand with its two's-complement negation.", "OF, SF, ZF, AF, PF, CF modified", "neg"},
	"mul":     {"Multiplies RAX (or EAX/AX/AL) by the unsigned operand and writes the double-width product to RDX:RAX (or narrower pair).", "OF, CF modified; SF, ZF, AF, PF undefined", "mul"},
	"imul":    {"Performs signed integer multiplication.", "OF, CF modified; SF, ZF, AF, PF undefined", "imul"},
	"div":     {"Performs unsigned division of RDX:RAX (or narrower pair) by the operand.", "all undefined", "div"},
	"idiv":    {"Performs signed division of RDX:RAX (or narrower pair) by the operand.", "all undefined", "idiv"},
	"and":     {"Computes bitwise AND of source and destination.", "SF, ZF, PF modified; OF, CF cleared; AF undefined", "and"},
	"or":      {"Computes bitwise OR of source and destination.", "SF, ZF, PF modified; OF, CF cleared; AF undefined", "or"},
	"xor":     {"Computes bitwise XOR of source and destination (commonly zeroes a register).", "SF, ZF, PF modified; OF, CF cleared; AF undefined", "xor"},
	"not":     {"Computes the bitwise one's-complement of the operand.", "none", "not"},
	"shl":     {"Shifts bits left, filling vacated low bits with zeros.", "OF, SF, ZF, PF, CF modified; AF undefined", "sal:sar:shl:shr"},
	"sal":     {"Arithmetic left shift (identical to SHL).", "OF, SF, ZF, PF, CF modified; AF undefined", "sal:sar:shl:shr"},
	"shr":     {"Logical right shift, filling vacated high bits with zeros.", "OF, SF, ZF, PF, CF modified; AF undefined", "sal:sar:shl:shr"},
	"sar":     {"Arithmetic right shift, preserving the sign bit.", "OF, SF, ZF, PF, CF modified; AF undefined", "sal:sar:shl:shr"},
	"rol":     {"Rotates bits left through the operand width.", "CF modified; OF modified for 1-bit rotates", "rcl:rcr:rol:ror"},
	"ror":     {"Rotates bits right through the operand width.", "CF modified; OF modified for 1-bit rotates", "rcl:rcr:rol:ror"},
	"cmp":     {"Subtracts source from destination to update flags without storing the result.", "OF, SF, ZF, AF, PF, CF modified", "cmp"},
	"test":    {"Computes bitwise AND to update flags without storing the result.", "SF, ZF, PF modified; OF, CF cleared; AF undefined", "test"},
	"bt":      {"Copies the selected bit into CF.", "CF modified; OF, SF, AF, PF undefined", "bt"},
	"bts":     {"Copies the selected bit into CF and sets it to 1.", "CF modified; OF, SF, AF, PF undefined", "bts"},
	"btr":     {"Copies the selected bit into CF and clears it to 0.", "CF modified; OF, SF, AF, PF undefined", "btr"},
	"btc":     {"Copies the selected bit into CF and toggles it.", "CF modified; OF, SF, AF, PF undefined", "btc"},
	"bsf":     {"Finds the index of the least significant set bit.", "ZF modified; others undefined", "bsf"},
	"bsr":     {"Finds the index of the most significant set bit.", "ZF modified; others undefined", "bsr"},
	"lzcnt":   {"Counts leading zero bits in the source operand.", "CF, ZF modified; others undefined", "lzcnt"},
	"tzcnt":   {"Counts trailing zero bits in the source operand.", "CF, ZF modified; others undefined", "tzcnt"},
	"popcnt":  {"Counts the number of set (1) bits in the source operand.", "ZF modified; OF, SF, AF, PF, CF cleared", "popcnt"},
	"jmp":     {"Transfers execution unconditionally to the target address.", "none", "jmp"},
	"call":    {"Pushes the return address and jumps to the target procedure.", "none", "call"},
	"ret":     {"Pops the return address from the stack and jumps to it.", "none", "ret"},
	"nop":     {"Performs no architectural operation (padding or alignment).", "none", "nop"},
	"endbr64": {"Marks a valid indirect-branch target for Intel CET control-flow protection.", "none", "endbr64"},
	"syscall": {"Invokes a 64-bit OS kernel system call using the number in RAX.", "none (saves RFLAGS to R11)", "syscall"},
	"sysret":  {"Returns from a 64-bit system call to user space (Ring 0).", "restores RFLAGS from R11", "sysret"},
	"cpuid":   {"Queries processor vendor, features, and cache topology into EAX–EDX.", "none", "cpuid"},
	"rdtsc":   {"Reads the 64-bit time-stamp counter into EDX:EAX.", "none", "rdtsc"},
	"rdtscp":  {"Serializing read of the time-stamp counter and processor ID.", "none", "rdtscp"},
	"rdrand":  {"Loads a hardware random value into the destination register.", "CF modified; OF, SF, ZF, AF, PF cleared", "rdrand"},
	"rdseed":  {"Loads a hardware random seed into the destination register.", "CF modified; OF, SF, ZF, AF, PF cleared", "rdseed"},
	"ud2":     {"Raises an undefined-opcode exception (#UD) intentionally.", "none", "ud2"},
	"hlt":     {"Halts instruction execution until an external interrupt or reset (Ring 0).", "none", "hlt"},
	"int":     {"Triggers a software interrupt vector.", "none", "intn:into:int3:int1"},
	"int3":    {"Triggers a breakpoint trap (#BP) for debuggers.", "none", "intn:into:int3:int1"},
	"iretq":   {"Returns from a 64-bit interrupt or exception handler.", "restores RFLAGS from stack", "iret:iretd:iretq"},
	"in":      {"Reads data from an I/O port into AL/AX/EAX.", "none", "in"},
	"out":     {"Writes data from AL/AX/EAX to an I/O port.", "none", "out"},
	"vmcall":  {"Requests a VM exit to the hypervisor from VMX non-root mode.", "may modify all flags on VM entry", "vmcall"},
	"vaddps":  {"Adds packed single-precision floating-point lanes.", "none", "addps"},
	"vaddpd":  {"Adds packed double-precision floating-point lanes.", "none", "addpd"},
	"addps":   {"Adds four packed single-precision floating-point values.", "none", "addps"},
	"addpd":   {"Adds two packed double-precision floating-point values.", "none", "addpd"},
	"aesenc":  {"Performs one round of AES encryption on an XMM state register.", "none", "aesenc"},
	"push2":   {"APX instruction that pushes two 64-bit GPRs onto the stack in one operation.", "none", ""},
	"pop2":    {"APX instruction that pops two 64-bit GPRs from the stack in one operation.", "none", ""},
	"cdq":     {"Sign-extends EAX into EDX:EAX.", "none", "cwd:cdq:cqo"},
	"cqo":     {"Sign-extends RAX into RDX:RAX.", "none", "cwd:cdq:cqo"},
	"cdqe":    {"Sign-extends EAX into RAX.", "none", "cbw:cwde:cdqe"},
	"cbw":     {"Sign-extends AL into AX.", "none", "cbw:cwde:cdqe"},
	"cwde":    {"Sign-extends AX into EAX.", "none", "cbw:cwde:cdqe"},
	"cwd":     {"Sign-extends AX into DX:AX.", "none", "cwd:cdq:cqo"},
}

// HoverAt builds structured hover documentation for the token at runeOff in src.
// Comments, strings, and numeric literals return false. assembler
// decides which text those are, and where statements end.
func HoverAt(src string, runeOff int, flavor SyntaxFlavor, assembler string, liveRegs map[string]LiveRegister, symLookup SymbolLookup) (HoverDoc, bool) {
	if src == "" {
		return HoverDoc{}, false
	}
	runes := []rune(src)
	if runeOff < 0 || runeOff >= len(runes) {
		return HoverDoc{}, false
	}

	line1 := 1 + countNewlines(runes[:runeOff])
	syscalls := AnalyzeSyscalls(src, flavor, assembler)
	var scHintStr string
	if sh, ok := SyscallHintAtLine(syscalls, line1); ok {
		scHintStr = fmt.Sprintf("%s — %s", sh.Spec.ShortLabel, sh.Spec.Signature)
	}

	tokens := TokenizeX86(src, assembler)
	for _, tok := range tokens {
		if runeOff < tok.Start || runeOff >= tok.End {
			continue
		}
		word := string(runes[tok.Start:tok.End])
		switch tok.Kind {
		case TokenComment, TokenString, TokenNumber:
			return HoverDoc{}, false
		case TokenMnemonic, TokenUnusualMnemonic:
			operands := ""
			for _, st := range statements(dialectOf(assembler, ""), string(runes[tok.End:])) {
				operands = st.code
				break
			}
			doc, ok := hoverMnemonic(word, operands, flavor)
			if ok && scHintStr != "" {
				doc.SyscallHint = scHintStr
			}
			return doc, ok
		case TokenRegister:
			doc, ok := hoverRegister(word, liveRegs)
			if ok && scHintStr != "" {
				doc.SyscallHint = scHintStr
			}
			return doc, ok
		case TokenLabel:
			if symLookup != nil {
				name := strings.TrimSuffix(word, ":")
				if kind, loc, comment, lineText, ok := symLookup(name); ok {
					return formatSymbolHover(name, kind, loc, comment, lineText), true
				}
			}
			return HoverDoc{}, false
		default:
			return HoverDoc{}, false
		}
	}

	// Unrecognized identifier (e.g. a label reference in `call sum_loop`).
	if symLookup != nil {
		if ident := identAtRune(runes, runeOff); ident != "" {
			if kind, loc, comment, lineText, ok := symLookup(ident); ok {
				return formatSymbolHover(ident, kind, loc, comment, lineText), true
			}
		}
	}
	return HoverDoc{}, false
}

// operandMnemonic is CanonicalMnemonic for a mnemonic whose operands are
// known. In AT&T syntax "movq" is MOV with a size suffix unless an operand is an
// XMM or MMX register, which makes it the SIMD instruction MOVQ.
func operandMnemonic(word, operands string, flavor SyntaxFlavor) (string, bool) {
	if flavor == SyntaxATT && strings.EqualFold(word, "movq") {
		lower := strings.ToLower(operands)
		if !strings.Contains(lower, "%xmm") && !strings.Contains(lower, "%mm") {
			return "mov", true
		}
	}
	return CanonicalMnemonic(word)
}

func hoverMnemonic(word, operands string, flavor SyntaxFlavor) (HoverDoc, bool) {
	lower := strings.ToLower(word)
	canon, ok := operandMnemonic(lower, operands, flavor)
	if !ok {
		return HoverDoc{}, false
	}
	entry, hasEntry := isaTable[canon]
	meta, hasMeta := coreDocs[canon]

	doc := HoverDoc{
		Title: strings.ToUpper(canon),
	}
	if lower != canon {
		doc.Subtitle = fmt.Sprintf("AT&T %s -> %s", lower, strings.ToUpper(canon))
	}

	if hasEntry {
		if entry.CPL == 0 {
			doc.Badges = append(doc.Badges, "RING 0")
		}
		if entry.Unusual {
			doc.Badges = append(doc.Badges, "UNUSUAL")
		}
		for _, tag := range entry.CPUID {
			if len(doc.Badges) >= 4 {
				break
			}
			if !slices.Contains(doc.Badges, tag) {
				doc.Badges = append(doc.Badges, tag)
			}
		}
		forms := entry.IntelForms
		if flavor == SyntaxATT && len(entry.ATTForms) > 0 {
			forms = entry.ATTForms
		}
		if len(forms) > 6 {
			forms = forms[:6]
		}
		doc.Forms = slices.Clone(forms)
	}

	if hasMeta {
		doc.Summary = meta.summary
		doc.Flags = meta.flags
		if meta.urlSlug != "" {
			doc.DocURL = "https://www.felixcloutier.com/x86/" + meta.urlSlug
		}
	} else {
		doc.Summary = synthesizeSummary(entry)
		doc.Flags = formatXEDFlags(entry.XEDFlags)
		if slug := defaultDocSlug(canon); slug != "" {
			doc.DocURL = "https://www.felixcloutier.com/x86/" + slug
		}
	}
	return doc, true
}

func hoverRegister(word string, liveRegs map[string]LiveRegister) (HoverDoc, bool) {
	info, ok := LookupRegister(word)
	if !ok {
		return HoverDoc{}, false
	}
	title := strings.ToUpper(info.Name)
	if info.Name != info.Parent {
		title = fmt.Sprintf("%s (%d-bit of %s)", strings.ToUpper(info.Name), info.Bits, strings.ToUpper(info.Parent))
	}
	doc := HoverDoc{
		Title:    title,
		Subtitle: info.ABIRole,
		Summary:  fmt.Sprintf("%d-bit x86-64 architectural register in the %s family.", info.Bits, strings.ToUpper(info.Parent)),
	}

	if liveRegs != nil {
		if lr, found := liveRegs[info.Parent]; found {
			val, bits, _, ok := ExtractSubRegister(info.Name, lr.Value)
			if ok {
				if lr.Changed {
					doc.Badges = append(doc.Badges, "CHANGED")
				}
				hexWidth := max(bits/4, 2)
				signed := signExtend(val, bits)
				doc.LiveValue = fmt.Sprintf("0x%0*x (%d, unsigned %d)", hexWidth, val, signed, val)
				if lr.PointsAt != "" && info.Name == info.Parent {
					doc.LiveValue += " " + lr.PointsAt
				}
			}
		}
	}
	return doc, true
}

func formatSymbolHover(name, kind, loc, comment, lineText string) HoverDoc {
	doc := HoverDoc{
		Title:    fmt.Sprintf("%s: %s", kind, name),
		Subtitle: loc,
		Summary:  comment,
	}
	if lineText != "" {
		doc.Forms = []string{lineText}
	}
	return doc
}

// SignatureHelp returns operand signature help for the instruction on the
// caret's statement. It activates only after whitespace following a mnemonic and
// counts top-level commas outside literals, brackets and parentheses. There is
// none inside a comment. assembler decides what is a literal, a comment and a
// statement.
func SignatureHelp(src string, runeOff int, flavor SyntaxFlavor, assembler string) (SigHelp, bool) {
	if src == "" {
		return SigHelp{}, false
	}
	runes := []rune(src)
	if runeOff < 0 || runeOff > len(runes) {
		return SigHelp{}, false
	}

	rules := dialectOf(assembler, "")
	beforeCaret, inComment := lastStatement(rules, string(runes[:runeOff]))
	if inComment || strings.TrimSpace(beforeCaret) == "" {
		return SigHelp{}, false
	}
	trimmed := strings.TrimLeft(beforeCaret, " \t")

	// Skip optional leading label:.
	if colon := findLabelColon(trimmed); colon >= 0 {
		trimmed = strings.TrimLeft(trimmed[colon+1:], " \t")
	}

	// Skip optional prefixes (lock, rep, repe, repz, repne, repnz).
	for {
		op, rest := splitFirstWord(trimmed)
		switch strings.ToLower(op) {
		case "lock", "rep", "repe", "repz", "repne", "repnz":
			if rest == "" {
				return SigHelp{}, false
			}
			trimmed = rest
			continue
		}
		break
	}

	// Require whitespace after mnemonic so help activates only once typing operands.
	spaceIdx := strings.IndexAny(trimmed, " \t")
	if spaceIdx < 0 {
		return SigHelp{}, false
	}
	mnem := strings.ToLower(trimmed[:spaceIdx])
	canon, ok := operandMnemonic(mnem, trimmed[spaceIdx+1:], flavor)
	if !ok {
		return SigHelp{}, false
	}
	entry := isaTable[canon]
	forms := entry.IntelForms
	if flavor == SyntaxATT && len(entry.ATTForms) > 0 {
		forms = entry.ATTForms
	}
	if len(forms) == 0 {
		return SigHelp{}, false
	}
	if len(forms) > 6 {
		forms = forms[:6]
	}

	active := max(len(splitOperands(trimmed[spaceIdx+1:], rules))-1, 0)

	summary := coreDocs[canon].summary
	if summary == "" {
		summary = synthesizeSummary(entry)
	}
	return SigHelp{
		Mnemonic:    strings.ToUpper(canon),
		Forms:       slices.Clone(forms),
		ActiveParam: active,
		Summary:     summary,
	}, true
}

func synthesizeSummary(entry ISAEntry) string {
	if len(entry.CPUID) > 0 {
		return fmt.Sprintf("x86-64 %s instruction (%s).", entry.Category, strings.Join(entry.CPUID, ", "))
	}
	if entry.Category != "" {
		return fmt.Sprintf("x86-64 %s instruction.", entry.Category)
	}
	return "x86-64 instruction."
}

func formatXEDFlags(raw string) string {
	if raw == "" {
		return "none"
	}
	return raw
}

// sharedPages names the reference pages that cover several instructions and so
// are not found under one mnemonic.
var sharedPages = map[string]string{
	"rep": "rep:repe:repz:repne:repnz", "repe": "rep:repe:repz:repne:repnz",
	"wait": "wait:fwait", "xlat": "xlat:xlatb",
	"movs": "movs:movsb:movsw:movsd:movsq", "lods": "lods:lodsb:lodsw:lodsd:lodsq",
	"stos": "stos:stosb:stosw:stosd:stosq", "scas": "scas:scasb:scasw:scasd",
	"cmps": "cmps:cmpsb:cmpsw:cmpsd:cmpsq", "ins": "ins:insb:insw:insd", "outs": "outs:outsb:outsw:outsd",
	"fclex": "fclex:fnclex", "finit": "finit:fninit", "fsave": "fsave:fnsave",
	"fstcw": "fstcw:fnstcw", "fstenv": "fstenv:fnstenv", "fstsw": "fstsw:fnstsw",
	"xacquire": "xacquire:xrelease", "xrelease": "xacquire:xrelease",
}

func defaultDocSlug(canon string) string {
	if page, ok := sharedPages[canon]; ok {
		return page
	}
	switch {
	case strings.HasPrefix(canon, "cmov"):
		return "cmovcc"
	case strings.HasPrefix(canon, "set"):
		return "setcc"
	case len(canon) >= 2 && canon[0] == 'j' && isControlFlow(canon):
		return "jcc"
	default:
		return canon
	}
}

func signExtend(val uint64, bits int) int64 {
	if bits >= 64 || bits <= 0 {
		return int64(val)
	}
	shift := 64 - bits
	return int64(val<<shift) >> shift
}

func countNewlines(runes []rune) int {
	n := 0
	for _, r := range runes {
		if r == '\n' {
			n++
		}
	}
	return n
}

func identAtRune(runes []rune, off int) string {
	if off < 0 || off >= len(runes) || !isIdentRune(runes[off]) {
		return ""
	}
	start := off
	for start > 0 && isIdentRune(runes[start-1]) {
		start--
	}
	end := off
	for end < len(runes) && isIdentRune(runes[end]) {
		end++
	}
	return string(runes[start:end])
}

func isIdentRune(r rune) bool {
	return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '.' || r == '$'
}
