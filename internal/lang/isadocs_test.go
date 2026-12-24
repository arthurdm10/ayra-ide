package lang_test

import (
	"slices"
	"strings"
	"testing"

	"asm-ide/internal/lang"
)

func TestHoverAtMnemonicIntelAndATT(t *testing.T) {
	t.Parallel()

	doc, ok := lang.HoverAt("mov rax, 1\n", 1, lang.SyntaxIntel, "", nil, nil)
	if !ok {
		t.Fatal("expected hover doc for mov")
	}
	if doc.Title != "MOV" {
		t.Errorf("Title = %q, want MOV", doc.Title)
	}
	if doc.Summary == "" {
		t.Error("Summary is empty")
	}
	if len(doc.Forms) == 0 {
		t.Error("expected Intel forms")
	}
	if doc.Flags != "none" {
		t.Errorf("Flags = %q, want none", doc.Flags)
	}
	if doc.DocURL != "https://www.felixcloutier.com/x86/mov" {
		t.Errorf("DocURL = %q", doc.DocURL)
	}

	doc, ok = lang.HoverAt("addq $1, %rax\n", 2, lang.SyntaxATT, "", nil, nil)
	if !ok {
		t.Fatal("expected hover doc for addq")
	}
	if doc.Title != "ADD" {
		t.Errorf("addq Title = %q, want ADD", doc.Title)
	}
	if !strings.Contains(doc.Subtitle, "addq") {
		t.Errorf("addq Subtitle = %q, expected mention of addq", doc.Subtitle)
	}
	for _, flag := range []string{"OF", "SF", "ZF", "AF", "PF", "CF"} {
		if !strings.Contains(doc.Flags, flag) {
			t.Errorf("addq Flags = %q, missing %s", doc.Flags, flag)
		}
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
		if !ok {
			t.Errorf("HoverAt(%q) returned !ok", tc.src)
			continue
		}
		if len(d.Forms) == 0 {
			t.Errorf("HoverAt(%q) has no forms", tc.src)
		}
		hasBadge := false
		for _, b := range d.Badges {
			if strings.Contains(b, tc.wantBadge) {
				hasBadge = true
				break
			}
		}
		if !hasBadge {
			t.Errorf("HoverAt(%q) badges = %v, want badge containing %q", tc.src, d.Badges, tc.wantBadge)
		}
	}

	vmDoc, ok := lang.HoverAt("vmcall", 1, lang.SyntaxIntel, "", nil, nil)
	if !ok || !slices.Contains(vmDoc.Badges, "RING 0") {
		t.Errorf("vmcall badges = %v, want RING 0", vmDoc.Badges)
	}
}

func TestHoverAtRegisterLiveAndIdle(t *testing.T) {
	t.Parallel()

	doc, ok := lang.HoverAt("movl $1, %eax", 10, lang.SyntaxATT, "", nil, nil)
	if !ok {
		t.Fatal("expected hover doc for eax register")
	}
	if !strings.Contains(doc.Title, "EAX") || !strings.Contains(doc.Title, "RAX") {
		t.Errorf("Title = %q, want EAX ... RAX", doc.Title)
	}
	if doc.LiveValue != "" {
		t.Errorf("idle LiveValue = %q, want empty", doc.LiveValue)
	}

	live := map[string]lang.LiveRegister{
		"rax": {Value: 0x11223344fffffffe, PrevValue: 0, Changed: true},
	}
	doc, ok = lang.HoverAt("mov eax, 1", 5, lang.SyntaxIntel, "", live, nil)
	if !ok {
		t.Fatal("expected live hover doc for eax")
	}
	if !strings.Contains(doc.LiveValue, "0xfffffffe") || !strings.Contains(doc.LiveValue, "-2") || !strings.Contains(doc.LiveValue, "4294967294") {
		t.Errorf("eax LiveValue = %q", doc.LiveValue)
	}
	if !slices.Contains(doc.Badges, "CHANGED") {
		t.Errorf("eax Badges = %v, want CHANGED", doc.Badges)
	}

	doc, ok = lang.HoverAt("mov ah, 1", 5, lang.SyntaxIntel, "", live, nil)
	if !ok {
		t.Fatal("expected live hover doc for ah")
	}
	if !strings.Contains(doc.LiveValue, "0xff") || !strings.Contains(doc.LiveValue, "-1") || !strings.Contains(doc.LiveValue, "255") {
		t.Errorf("ah LiveValue = %q", doc.LiveValue)
	}
}

func TestHoverAtSyscallSite(t *testing.T) {
	t.Parallel()

	src := "mov eax, 60\nmov rdi, 0\nsyscall\n"
	syscallOff := len([]rune("mov eax, 60\nmov rdi, 0\n")) + 2
	doc, ok := lang.HoverAt(src, syscallOff, lang.SyntaxIntel, "", nil, nil)
	if !ok {
		t.Fatal("expected hover doc for syscall")
	}
	if !strings.Contains(doc.SyscallHint, "exit(rdi)") {
		t.Errorf("syscall SyscallHint = %q, want exit(rdi)", doc.SyscallHint)
	}

	doc, ok = lang.HoverAt(src, 1, lang.SyntaxIntel, "", nil, nil)
	if !ok || !strings.Contains(doc.SyscallHint, "exit(rdi)") {
		t.Errorf("load line SyscallHint = %q, want exit(rdi)", doc.SyscallHint)
	}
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
	if !ok {
		t.Fatal("expected hover doc for sum_loop")
	}
	if !strings.Contains(doc.Title, "sum_loop") || !strings.Contains(doc.Subtitle, "math.s:12") || !strings.Contains(doc.Summary, "sums array") {
		t.Errorf("symbol doc = %+v", doc)
	}

	if _, ok := lang.HoverAt("mov rax, 1 ; comment\n", 15, lang.SyntaxIntel, "", nil, lookup); ok {
		t.Error("expected no hover inside comment")
	}
	if _, ok := lang.HoverAt(`db "hello world"`, 7, lang.SyntaxIntel, "", nil, lookup); ok {
		t.Error("expected no hover inside string")
	}
}

func TestSignatureHelpIntelAndATT(t *testing.T) {
	t.Parallel()

	sh, ok := lang.SignatureHelp("mov rax, ", 9, lang.SyntaxIntel, "")
	if !ok || sh.Mnemonic != "MOV" || sh.ActiveParam != 1 || len(sh.Forms) == 0 {
		t.Fatalf("mov sighelp = %+v (ok=%v)", sh, ok)
	}

	sh, ok = lang.SignatureHelp("mov rax, [rbx + rcx*4, ", 23, lang.SyntaxIntel, "")
	if !ok || sh.ActiveParam != 1 {
		t.Fatalf("bracket comma sighelp = %+v (ok=%v), want ActiveParam=1", sh, ok)
	}

	sh, ok = lang.SignatureHelp("vfmadd213pd ymm0, ymm1, ", 24, lang.SyntaxIntel, "")
	if !ok || sh.ActiveParam != 2 {
		t.Fatalf("vfmadd sighelp = %+v (ok=%v), want ActiveParam=2", sh, ok)
	}

	sh, ok = lang.SignatureHelp("addq $1, ", 9, lang.SyntaxATT, "")
	if !ok || sh.Mnemonic != "ADD" || sh.ActiveParam != 1 || len(sh.Forms) == 0 {
		t.Fatalf("ATT addq sighelp = %+v (ok=%v)", sh, ok)
	}

	sh, ok = lang.SignatureHelp("_start: mov rax, ", 17, lang.SyntaxIntel, "")
	if !ok || sh.Mnemonic != "MOV" || sh.ActiveParam != 1 {
		t.Fatalf("label-prefixed sighelp = %+v (ok=%v)", sh, ok)
	}

	if _, ok := lang.SignatureHelp("; mov rax, 1", 10, lang.SyntaxIntel, ""); ok {
		t.Error("expected no signature help inside comment")
	}
	if _, ok := lang.SignatureHelp("_start:", 7, lang.SyntaxIntel, ""); ok {
		t.Error("expected no signature help on bare label")
	}
}
