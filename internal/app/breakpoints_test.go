package app

import (
	"slices"
	"testing"

	"asm-ide/internal/debug"
)

func TestLaunchBreakpoints(t *testing.T) {
	const root = "/ws"
	lines := func(ls ...int) map[int]struct{} {
		m := make(map[int]struct{}, len(ls))
		for _, l := range ls {
			m[l] = struct{}{}
		}
		return m
	}
	tests := []struct {
		name      string
		bps       map[string]map[int]struct{}
		builtID   string
		builtPath string
		want      []debug.Breakpoint
	}{
		{
			name:      "dirty built doc maps to the temp path",
			bps:       map[string]map[int]struct{}{"main.s": lines(7, 3)},
			builtID:   "main.s",
			builtPath: "/tmp/asm-ide-1/main.s",
			want:      []debug.Breakpoint{{File: "/tmp/asm-ide-1/main.s", Line: 3}, {File: "/tmp/asm-ide-1/main.s", Line: 7}},
		},
		{
			name:      "clean built doc maps to root/ID",
			bps:       map[string]map[int]struct{}{"src/main.s": lines(4)},
			builtID:   "src/main.s",
			builtPath: "/ws/src/main.s",
			want:      []debug.Breakpoint{{File: "/ws/src/main.s", Line: 4}},
		},
		{
			name:      "include doc maps to root/inc/lib.inc",
			bps:       map[string]map[int]struct{}{"main.s": lines(3), "inc/lib.inc": lines(2)},
			builtID:   "main.s",
			builtPath: "/tmp/asm-ide-1/main.s",
			want:      []debug.Breakpoint{{File: "/tmp/asm-ide-1/main.s", Line: 3}, {File: "/ws/inc/lib.inc", Line: 2}},
		},
		{
			name:      "unbuilt scratch doc is skipped",
			bps:       map[string]map[int]struct{}{"scratch:1": lines(5), "scratch:2": lines(1)},
			builtID:   "scratch:2",
			builtPath: "/tmp/asm-ide-2/main.s",
			want:      []debug.Breakpoint{{File: "/tmp/asm-ide-2/main.s", Line: 1}},
		},
		{
			name:      "empty set gives nil",
			bps:       map[string]map[int]struct{}{},
			builtID:   "main.s",
			builtPath: "/ws/main.s",
			want:      nil,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := launchBreakpoints(tt.bps, tt.builtID, tt.builtPath, root)
			if !slices.Equal(got, tt.want) {
				t.Fatalf("launchBreakpoints() = %v, want %v", got, tt.want)
			}
			if tt.want == nil && got != nil {
				t.Fatalf("launchBreakpoints() = %#v, want nil", got)
			}
		})
	}
}

func TestDocForFile(t *testing.T) {
	const (
		root      = "/ws"
		builtID   = "main.s"
		builtPath = "/tmp/asm-ide-1/main.s"
	)
	tests := []struct {
		name   string
		file   string
		wantID string
		wantOK bool
	}{
		{"temp path maps to the built ID", "/tmp/asm-ide-1/main.s", "main.s", true},
		{"include under root", "/ws/inc/lib.inc", "inc/lib.inc", true},
		{"unclean include under root", "/ws/inc/../inc/lib.inc", "inc/lib.inc", true},
		{"file outside root", "/usr/lib/x.s", "", false},
		{"root itself", "/ws", "", false},
		{"no source", "", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			id, ok := docForFile(tt.file, builtID, builtPath, root)
			if id != tt.wantID || ok != tt.wantOK {
				t.Fatalf("docForFile(%q) = (%q, %v), want (%q, %v)", tt.file, id, ok, tt.wantID, tt.wantOK)
			}
		})
	}
}
