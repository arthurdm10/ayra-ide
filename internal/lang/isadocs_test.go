package lang_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/arthurdm10/ayra-ide/internal/lang"
)

func TestHoverAtMnemonicIntelAndATT(t *testing.T) {
	t.Parallel()

	doc, ok := lang.HoverAt("mov rax, 1\n", 1, lang.SyntaxIntel, "", nil, nil)
	require.True(t, ok, "expected hover doc for mov")
	assert.Equal(t, "MOV", doc.Title, "Title = %q, want MOV", doc.Title)
	assert.NotEmpty(t, doc.Summary, "Summary is empty")
	assert.NotEmpty(t, doc.Forms, "expected Intel forms")
	assert.Equal(t, "none", doc.Flags, "Flags = %q, want none", doc.Flags)
	assert.Equal(t, "https://www.felixcloutier.com/x86/mov", doc.DocURL)

	doc, ok = lang.HoverAt("addq $1, %rax\n", 2, lang.SyntaxATT, "", nil, nil)
	require.True(t, ok, "expected hover doc for addq")
	assert.Equal(t, "ADD", doc.Title, "addq Title = %q, want ADD", doc.Title)
	assert.Contains(t, doc.Subtitle, "addq", "addq Subtitle = %q, expected mention of addq", doc.Subtitle)
	for _, flag := range []string{"OF", "SF", "ZF", "AF", "PF", "CF"} {
		assert.Contains(t, doc.Flags, flag, "addq Flags = %q, missing %s", doc.Flags, flag)
	}

	for _, tc := range []struct {
		src       string
		wantBadge string
	}{
		{"vaddps ymm0, ymm1, ymm2", "AVX"},
		{"vpternlogd zmm0, zmm1, zmm2, 0xff", "AVX512"},
		{"vmcall", "UNUSUAL"},
		{"push2 rax, rbx", "APX"},
	} {
		d, ok := lang.HoverAt(tc.src, 1, lang.SyntaxIntel, "", nil, nil)
		if !assert.True(t, ok, "HoverAt(%q) returned !ok", tc.src) {
			continue
		}
		assert.NotEmpty(t, d.Forms, "HoverAt(%q) has no forms", tc.src)
		hasBadge := false
		for _, b := range d.Badges {
			if strings.Contains(b, tc.wantBadge) {
				hasBadge = true
				break
			}
		}
		assert.True(t, hasBadge, "HoverAt(%q) badges = %v, want badge containing %q", tc.src, d.Badges, tc.wantBadge)
	}

	vmDoc, ok := lang.HoverAt("vmcall", 1, lang.SyntaxIntel, "", nil, nil)
	assert.True(t, ok, "vmcall badges = %v, want RING 0", vmDoc.Badges)
	assert.Contains(t, vmDoc.Badges, "RING 0", "vmcall badges = %v, want RING 0", vmDoc.Badges)
}

func TestHoverAtRegisterLiveAndIdle(t *testing.T) {
	t.Parallel()

	doc, ok := lang.HoverAt("movl $1, %eax", 10, lang.SyntaxATT, "", nil, nil)
	require.True(t, ok, "expected hover doc for eax register")
	assert.Contains(t, doc.Title, "EAX")
	assert.Contains(t, doc.Title, "RAX")
	assert.Empty(t, doc.LiveValue, "idle LiveValue")

	live := map[string]lang.LiveRegister{
		"rax": {Value: 0x11223344fffffffe, PrevValue: 0, Changed: true},
	}
	doc, ok = lang.HoverAt("mov eax, 1", 5, lang.SyntaxIntel, "", live, nil)
	require.True(t, ok, "expected live hover doc for eax")
	assert.Contains(t, doc.LiveValue, "0xfffffffe", "eax LiveValue")
	assert.Contains(t, doc.LiveValue, "-2", "eax LiveValue")
	assert.Contains(t, doc.LiveValue, "4294967294", "eax LiveValue")
	assert.Contains(t, doc.Badges, "CHANGED", "eax Badges = %v, want CHANGED", doc.Badges)

	doc, ok = lang.HoverAt("mov ah, 1", 5, lang.SyntaxIntel, "", live, nil)
	require.True(t, ok, "expected live hover doc for ah")
	assert.Contains(t, doc.LiveValue, "0xff", "ah LiveValue")
	assert.Contains(t, doc.LiveValue, "-1", "ah LiveValue")
	assert.Contains(t, doc.LiveValue, "255", "ah LiveValue")

	live["rsi"] = lang.LiveRegister{Value: 0x402000, PointsAt: `<msg> [data] → "hi"`}
	doc, _ = lang.HoverAt("mov rsi, 1", 5, lang.SyntaxIntel, "", live, nil)
	assert.Equal(t, `0x0000000000402000 (4202496, unsigned 4202496) <msg> [data] → "hi"`, doc.LiveValue)
	doc, _ = lang.HoverAt("mov esi, 1", 5, lang.SyntaxIntel, "", live, nil)
	assert.NotContains(t, doc.LiveValue, "msg", "half of a pointer points at nothing")
}

func TestHoverAtSyscallSite(t *testing.T) {
	t.Parallel()

	src := "mov eax, 60\nmov rdi, 0\nsyscall\n"
	syscallOff := len([]rune("mov eax, 60\nmov rdi, 0\n")) + 2
	doc, ok := lang.HoverAt(src, syscallOff, lang.SyntaxIntel, "", nil, nil)
	require.True(t, ok, "expected hover doc for syscall")
	assert.Contains(t, doc.SyscallHint, "exit(rdi)", "syscall SyscallHint = %q, want exit(rdi)", doc.SyscallHint)

	doc, ok = lang.HoverAt(src, 1, lang.SyntaxIntel, "", nil, nil)
	assert.True(t, ok, "load line SyscallHint = %q, want exit(rdi)", doc.SyscallHint)
	assert.Contains(t, doc.SyscallHint, "exit(rdi)", "load line SyscallHint = %q, want exit(rdi)", doc.SyscallHint)
}

func TestHoverAtSymbolAndComment(t *testing.T) {
	t.Parallel()

	lookup := func(name string) (kind, location, comment, lineText string, ok bool) {
		if name == "sum_loop" {
			return "label", "math.s:12", "sums array elements", "sum_loop:", true
		}
		return "", "", "", "", false
	}

	doc, ok := lang.HoverAt("call sum_loop ; ignore\n", 7, lang.SyntaxIntel, "", nil, lookup)
	require.True(t, ok, "expected hover doc for sum_loop")
	assert.Contains(t, doc.Title, "sum_loop", "symbol doc")
	assert.Contains(t, doc.Subtitle, "math.s:12", "symbol doc")
	assert.Contains(t, doc.Summary, "sums array", "symbol doc")

	_, inComment := lang.HoverAt("mov rax, 1 ; comment\n", 15, lang.SyntaxIntel, "", nil, lookup)
	assert.False(t, inComment, "expected no hover inside comment")
	_, inString := lang.HoverAt(`db "hello world"`, 7, lang.SyntaxIntel, "", nil, lookup)
	assert.False(t, inString, "expected no hover inside string")
}

func TestSignatureHelpIntelAndATT(t *testing.T) {
	t.Parallel()

	sh, ok := lang.SignatureHelp("mov rax, ", 9, lang.SyntaxIntel, "")
	require.True(t, ok, "mov sighelp = %+v (ok=%v)", sh, ok)
	require.Equal(t, "MOV", sh.Mnemonic, "mov sighelp = %+v (ok=%v)", sh, ok)
	require.Equal(t, 1, sh.ActiveParam, "mov sighelp = %+v (ok=%v)", sh, ok)
	require.NotEmpty(t, sh.Forms, "mov sighelp = %+v (ok=%v)", sh, ok)

	sh, ok = lang.SignatureHelp("mov rax, [rbx + rcx*4, ", 23, lang.SyntaxIntel, "")
	require.True(t, ok, "bracket comma sighelp = %+v (ok=%v), want ActiveParam=1", sh, ok)
	require.Equal(t, 1, sh.ActiveParam, "bracket comma sighelp = %+v (ok=%v), want ActiveParam=1", sh, ok)

	sh, ok = lang.SignatureHelp("vfmadd213pd ymm0, ymm1, ", 24, lang.SyntaxIntel, "")
	require.True(t, ok, "vfmadd sighelp = %+v (ok=%v), want ActiveParam=2", sh, ok)
	require.Equal(t, 2, sh.ActiveParam, "vfmadd sighelp = %+v (ok=%v), want ActiveParam=2", sh, ok)

	sh, ok = lang.SignatureHelp("addq $1, ", 9, lang.SyntaxATT, "")
	require.True(t, ok, "ATT addq sighelp = %+v (ok=%v)", sh, ok)
	require.Equal(t, "ADD", sh.Mnemonic, "ATT addq sighelp = %+v (ok=%v)", sh, ok)
	require.Equal(t, 1, sh.ActiveParam, "ATT addq sighelp = %+v (ok=%v)", sh, ok)
	require.NotEmpty(t, sh.Forms, "ATT addq sighelp = %+v (ok=%v)", sh, ok)

	sh, ok = lang.SignatureHelp("_start: mov rax, ", 17, lang.SyntaxIntel, "")
	require.True(t, ok, "label-prefixed sighelp = %+v (ok=%v)", sh, ok)
	require.Equal(t, "MOV", sh.Mnemonic, "label-prefixed sighelp = %+v (ok=%v)", sh, ok)
	require.Equal(t, 1, sh.ActiveParam, "label-prefixed sighelp = %+v (ok=%v)", sh, ok)

	_, inComment := lang.SignatureHelp("; mov rax, 1", 10, lang.SyntaxIntel, "")
	assert.False(t, inComment, "expected no signature help inside comment")
	_, onLabel := lang.SignatureHelp("_start:", 7, lang.SyntaxIntel, "")
	assert.False(t, onLabel, "expected no signature help on bare label")
}

var conditionSynonyms = map[string]string{
	"c": "b", "nae": "b", "nb": "ae", "nc": "ae", "z": "e", "nz": "ne", "na": "be",
	"nbe": "a", "pe": "p", "po": "np", "nge": "l", "nl": "ge", "ng": "le", "nle": "g",
}

func TestEveryConditionSpellingAndPrefixIsAMnemonic(t *testing.T) {
	t.Parallel()

	words := []string{"lock", "pause", "int3", "endbr32", "sysretq", "sysretl", "jnbe", "cmovnae"}
	for _, family := range []string{"j", "cmov", "set"} {
		for syn, cc := range conditionSynonyms {
			words = append(words, family+syn, family+cc)
		}
	}
	for syn, cc := range conditionSynonyms {
		for _, suffix := range []string{"w", "l", "q"} {
			words = append(words, "cmov"+syn+suffix, "cmov"+cc+suffix)
		}
	}
	for _, word := range words {
		tokens := lang.TokenizeX86(word, "")
		require.Len(t, tokens, 1, word)
		assert.Contains(t, []lang.TokenKind{lang.TokenMnemonic, lang.TokenUnusualMnemonic}, tokens[0].Kind, word)

		label := lang.TokenizeX86(word+":", "")
		require.Len(t, label, 1, word)
		assert.Equal(t, lang.TokenLabel, label[0].Kind, word)
	}

	int3, ok := lang.LookupISA("int3")
	require.True(t, ok)
	assert.Equal(t, "int3", int3.Mnemonic)
	doc, ok := lang.HoverAt("jnbe done", 1, lang.SyntaxIntel, "", nil, nil)
	require.True(t, ok)
	assert.Equal(t, "https://www.felixcloutier.com/x86/jcc", doc.DocURL)
}

func TestConditionSynonymsMatchTheirTwin(t *testing.T) {
	t.Parallel()

	for _, family := range []string{"j", "cmov", "set"} {
		for syn, cc := range conditionSynonyms {
			got, ok := lang.LookupISA(family + syn)
			require.True(t, ok, "%s%s", family, syn)
			want, ok := lang.LookupISA(family + cc)
			require.True(t, ok, "%s%s", family, cc)
			assert.NotEmpty(t, got.IntelForms, "%s%s", family, syn)

			want.Mnemonic = family + syn
			want.IntelForms, want.ATTForms = slices.Clone(want.IntelForms), slices.Clone(want.ATTForms)
			for _, forms := range [][]string{want.IntelForms, want.ATTForms} {
				for i, form := range forms {
					op, rest, _ := strings.Cut(form, " ")
					op = strings.Replace(op, family+cc, family+syn, 1)
					op = strings.Replace(op, strings.ToUpper(family+cc), strings.ToUpper(family+syn), 1)
					forms[i] = op + " " + rest
				}
			}
			assert.ElementsMatch(t, want.IntelForms, got.IntelForms, "%s%s", family, syn)
			assert.ElementsMatch(t, want.ATTForms, got.ATTForms, "%s%s", family, syn)
			want.IntelForms, got.IntelForms, want.ATTForms, got.ATTForms = nil, nil, nil, nil
			assert.Equal(t, want, got, "%s%s", family, syn)
		}
	}
}

func TestHoverOldInstructionsDoNotSayAPX(t *testing.T) {
	t.Parallel()

	for _, src := range []string{
		"setz al", "cmovz rax, rbx", "andn rax, rbx, rcx", "lzcnt rax, rbx",
		"adcx rax, rbx", "kmovw k1, eax", "movdiri [rax], rbx", "aadd [rax], rbx",
	} {
		doc, ok := lang.HoverAt(src, 1, lang.SyntaxIntel, "", nil, nil)
		require.True(t, ok, src)
		assert.NotContains(t, strings.Join(doc.Badges, " "), "APX", src)
		assert.NotContains(t, doc.Summary, "APX", src)
		assert.NotEmpty(t, doc.Forms, src)
	}
}

func TestAPXIsNotRequiredByOldInstructions(t *testing.T) {
	t.Parallel()

	newInAPX := []string{"ccmp", "ctest", "cfcmov", "setzu", "imulzu", "jmpabs", "push2", "pop2", "pushp", "popp"}
	for _, mnem := range lang.AllMnemonics() {
		if slices.ContainsFunc(newInAPX, func(p string) bool { return strings.HasPrefix(mnem, p) }) {
			continue
		}
		entry, ok := lang.LookupISA(mnem)
		require.True(t, ok, mnem)
		assert.NotEqual(t, "APX", entry.Category, mnem)
		assert.NotContains(t, strings.Join(entry.CPUID, " "), "APX", mnem)
	}

	andn, ok := lang.LookupISA("andn")
	require.True(t, ok)
	assert.Equal(t, []string{"BMI1"}, andn.CPUID)
}

func TestATTMovqBetweenGeneralRegistersIsMOV(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		src    string
		flavor lang.SyntaxFlavor
		want   string
	}{
		{"movq $1, %rax", lang.SyntaxATT, "MOV"},
		{"movq (%rsp), %rax # not %xmm0", lang.SyntaxATT, "MOV"},
		{"movq %rax, %rbx; movq %rax, %xmm0", lang.SyntaxATT, "MOV"},
		{"movq %rax, %xmm0", lang.SyntaxATT, "MOVQ"},
		{"movq %MM1, %rax", lang.SyntaxATT, "MOVQ"},
		{"movq rax, xmm0", lang.SyntaxIntel, "MOVQ"},
		{"movq rax, rbx", lang.SyntaxIntel, "MOVQ"},
	} {
		doc, ok := lang.HoverAt(tc.src, 1, tc.flavor, "", nil, nil)
		require.True(t, ok, tc.src)
		assert.Equal(t, tc.want, doc.Title, tc.src)

		first, _, _ := strings.Cut(tc.src, ";")
		first, _, _ = strings.Cut(first, "#")
		help, ok := lang.SignatureHelp(first, len(first), tc.flavor, "")
		require.True(t, ok, tc.src)
		assert.Equal(t, tc.want, help.Mnemonic, tc.src)
	}
}

// Every URL here answered 200 when it was added.
func TestHoverDocURLsOfSharedPages(t *testing.T) {
	t.Parallel()

	pages := map[string]string{
		"rep": "rep:repe:repz:repne:repnz", "repe": "rep:repe:repz:repne:repnz",
		"wait": "wait:fwait", "xlat": "xlat:xlatb",
		"movs": "movs:movsb:movsw:movsd:movsq", "lods": "lods:lodsb:lodsw:lodsd:lodsq",
		"stos": "stos:stosb:stosw:stosd:stosq", "scas": "scas:scasb:scasw:scasd",
		"cmps": "cmps:cmpsb:cmpsw:cmpsd:cmpsq", "ins": "ins:insb:insw:insd", "outs": "outs:outsb:outsw:outsd",
		"fclex": "fclex:fnclex", "finit": "finit:fninit", "fsave": "fsave:fnsave",
		"fstcw": "fstcw:fnstcw", "fstenv": "fstenv:fnstenv", "fstsw": "fstsw:fnstsw",
		"xacquire": "xacquire:xrelease", "xrelease": "xacquire:xrelease",
		"int": "intn:into:int3:int1", "int3": "intn:into:int3:int1",
		"lock": "lock", "pause": "pause", "sal": "sal:sar:shl:shr",
		"jnbe": "jcc", "cmovnae": "cmovcc", "setc": "setcc",
	}
	for word, page := range pages {
		doc, ok := lang.HoverAt(word, 0, lang.SyntaxIntel, "", nil, nil)
		require.True(t, ok, word)
		assert.Equal(t, "https://www.felixcloutier.com/x86/"+page, doc.DocURL, word)
	}
}

func TestShiftsKeepTheirByteForms(t *testing.T) {
	t.Parallel()

	for _, mnem := range []string{"shl", "shr", "sar", "rol", "ror", "rcl", "rcr"} {
		entry, ok := lang.LookupISA(mnem)
		require.True(t, ok, mnem)
		for _, src := range []string{"1", "CL", "imm8"} {
			assert.Contains(t, entry.IntelForms, strings.ToUpper(mnem)+" r/m8, "+src, mnem)
		}
	}
}
