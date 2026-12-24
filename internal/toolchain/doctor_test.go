package toolchain

import (
	"context"
	"slices"
	"strings"
	"testing"
)

func TestCheckToolMissing(t *testing.T) {
	st := checkTool(context.Background(), "asm-ide-no-such-tool", "--version")
	if st.Err == nil || st.Path != "" {
		t.Fatalf("got %+v, want Err set and empty Path", st)
	}
}

func TestCheckToolFound(t *testing.T) {
	st := checkTool(context.Background(), "go", "version")
	if st.Err != nil || !strings.HasPrefix(st.Version, "go version") {
		t.Fatalf("got %+v, want Version starting with %q", st, "go version")
	}
}

func TestDoctorOrder(t *testing.T) {
	var names, optional []string
	for _, st := range Doctor(context.Background()) {
		names = append(names, st.Name)
		if st.OptionalFor != "" {
			optional = append(optional, st.Name)
		}
	}
	if want := []string{"as", "ld", "objdump", "gcc", "gdb", "nasm", "clang", "rr"}; !slices.Equal(names, want) {
		t.Fatalf("names = %v, want %v", names, want)
	}
	if !slices.Equal(optional, []string{"clang", "rr"}) {
		t.Fatalf("optional = %v, want clang and rr", optional)
	}
}

func TestStatusWord(t *testing.T) {
	tests := []struct {
		name, version, want string
	}{
		{"gdb", "GNU gdb (GDB) 18.1", "ok"},
		{"gdb", "GNU gdb (Ubuntu 10.2-0ubuntu1) 10.2", "warn"},
		{"gdb", "GNU gdb (GDB) 12.0", "ok"},
		{"gdb", "gdb of unknown vintage", "ok"},
		{"as", "GNU assembler 2.4", "ok"},
	}
	for _, tt := range tests {
		if got := StatusWord(ToolStatus{Name: tt.name, Version: tt.version}); got != tt.want {
			t.Errorf("StatusWord(%s %q) = %q, want %q", tt.name, tt.version, got, tt.want)
		}
	}
}
