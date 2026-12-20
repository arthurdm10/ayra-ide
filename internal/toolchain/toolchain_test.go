package toolchain

import (
	"strings"
	"testing"
	"time"
)

func TestDefaultSourceNonEmpty(t *testing.T) {
	if !strings.Contains(DefaultSource(KindGAS), ".intel_syntax noprefix") {
		t.Fatalf("expected GAS default source to use Intel syntax")
	}
	if !strings.Contains(DefaultSource(KindNASM), "section .text") {
		t.Fatalf("expected NASM default source to declare section .text")
	}
}

func TestRunEmptyBinaryPath(t *testing.T) {
	if _, err := Run(t.Context(), "", time.Second); err == nil {
		t.Fatalf("expected error for empty binary path")
	}
}

func TestBuildResultCleanupNilAndEmpty(t *testing.T) {
	var nilRes *BuildResult
	if err := nilRes.Cleanup(); err != nil {
		t.Fatalf("nil Cleanup returned error: %v", err)
	}
	if err := (&BuildResult{}).Cleanup(); err != nil {
		t.Fatalf("empty WorkDir Cleanup returned error: %v", err)
	}
}

func TestLimitedBufferCap(t *testing.T) {
	b := &limitedBuffer{limit: 8}
	n, err := b.Write([]byte("hello"))
	if err != nil || n != 5 || b.truncated {
		t.Fatalf("unexpected first write: n=%d err=%v truncated=%v", n, err, b.truncated)
	}
	n, err = b.Write([]byte(" world!!!"))
	if err != nil || n != 9 || !b.truncated {
		t.Fatalf("unexpected second write: n=%d err=%v truncated=%v", n, err, b.truncated)
	}
	if got := b.String(); got != "hello wo" {
		t.Fatalf("got %q, want %q", got, "hello wo")
	}
}
