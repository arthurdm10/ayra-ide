package lang_test

import (
	"testing"

	"asm-ide/internal/lang"
)

func TestFindMatchesBasicAndCase(t *testing.T) {
	t.Parallel()

	matches, err := lang.FindMatches("aaaa", "aa", lang.SearchOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(matches) != 2 || matches[0].Start != 0 || matches[0].End != 2 || matches[1].Start != 2 || matches[1].End != 4 {
		t.Fatalf("non-overlapping matches = %+v", matches)
	}

	mInsens, err := lang.FindMatches("MOV mov Mov", "mov", lang.SearchOptions{CaseSensitive: false})
	if err != nil || len(mInsens) != 3 {
		t.Fatalf("case-insensitive = %+v (err=%v), want 3", mInsens, err)
	}
	mSens, err := lang.FindMatches("MOV mov Mov", "mov", lang.SearchOptions{CaseSensitive: true})
	if err != nil || len(mSens) != 1 || mSens[0].Start != 4 {
		t.Fatalf("case-sensitive = %+v (err=%v), want 1 at 4", mSens, err)
	}

	empty, err := lang.FindMatches("hello", "", lang.SearchOptions{})
	if err != nil || len(empty) != 0 {
		t.Fatalf("empty query = %+v (err=%v), want nil, nil", empty, err)
	}
}

func TestFindMatchesWholeWord(t *testing.T) {
	t.Parallel()

	src := "mov rax, 1\nmov %rax, %rbx\nmy_rax:\nrax2:\n"
	matches, err := lang.FindMatches(src, "rax", lang.SearchOptions{WholeWord: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(matches) != 2 {
		t.Fatalf("whole-word matches = %+v, want 2", matches)
	}
	if matches[0].Line != 1 || matches[1].Line != 2 {
		t.Errorf("match lines = %d, %d; want 1, 2", matches[0].Line, matches[1].Line)
	}
}

func TestFindMatchesRegexAndInvalid(t *testing.T) {
	t.Parallel()

	matches, err := lang.FindMatches("mov rax, rbx", `r(ax|bx)`, lang.SearchOptions{Regex: true})
	if err != nil || len(matches) != 2 {
		t.Fatalf("regex matches = %+v (err=%v), want 2", matches, err)
	}

	if _, err := lang.FindMatches("abc", "[unclosed", lang.SearchOptions{Regex: true}); err == nil {
		t.Fatal("expected error for invalid regex")
	}

	zw, err := lang.FindMatches("a\nb\n", "^", lang.SearchOptions{Regex: true})
	if err != nil {
		t.Fatalf("zero-width regex err = %v", err)
	}
	if len(zw) > 4 {
		t.Fatalf("zero-width regex returned too many matches: %d", len(zw))
	}
}

func TestFindMatchesUTF8RuneOffsets(t *testing.T) {
	t.Parallel()

	src := "# héllo 世界\nmov rax, 1\n"
	runes := []rune(src)
	matches, err := lang.FindMatches(src, "rax", lang.SearchOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(matches) != 1 {
		t.Fatalf("got %d matches, want 1", len(matches))
	}
	m := matches[0]
	if got := string(runes[m.Start:m.End]); got != "rax" {
		t.Errorf("rune slice = %q, want rax (offsets %d..%d)", got, m.Start, m.End)
	}
	if m.Line != 2 || m.Col != 5 {
		t.Errorf("pos = %d:%d, want 2:5", m.Line, m.Col)
	}
}
