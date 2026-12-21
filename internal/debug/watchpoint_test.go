package debug

import "testing"

func TestWrapWatchExpr(t *testing.T) {
	okCases := []struct {
		spec WatchpointSpec
		want string
	}{
		{WatchpointSpec{Expr: "counter", Width: 8, Kind: WatchWrite}, "*(unsigned long*)&(counter)"},
		{WatchpointSpec{Expr: "buf", Width: 1, Kind: WatchRead}, "*(unsigned char*)&(buf)"},
		{WatchpointSpec{Expr: "w", Width: 2, Kind: WatchWrite}, "*(unsigned short*)&(w)"},
		{WatchpointSpec{Expr: "0x402000", Width: 4, Kind: WatchAccess}, "*(unsigned int*)(0x402000)"},
		{WatchpointSpec{Expr: "*(long*)&x", Width: 8, Kind: WatchWrite}, "*(long*)&x"},
	}
	for _, tc := range okCases {
		got, err := wrapWatchExpr(tc.spec)
		if err != nil {
			t.Errorf("wrapWatchExpr(%+v) unexpected error: %v", tc.spec, err)
			continue
		}
		if got != tc.want {
			t.Errorf("wrapWatchExpr(%+v) = %q, want %q", tc.spec, got, tc.want)
		}
	}

	if got := watchInsertCmd(WatchpointSpec{Kind: WatchWrite}, "*(unsigned long*)&(x)"); got != `-break-watch "*(unsigned long*)&(x)"` {
		t.Errorf("WatchWrite cmd = %q", got)
	}
	if got := watchInsertCmd(WatchpointSpec{Kind: WatchRead}, "*(unsigned long*)&(x)"); got != `-break-watch -r "*(unsigned long*)&(x)"` {
		t.Errorf("WatchRead cmd = %q", got)
	}
	if got := watchInsertCmd(WatchpointSpec{Kind: WatchAccess}, "*(unsigned long*)&(x)"); got != `-break-watch -a "*(unsigned long*)&(x)"` {
		t.Errorf("WatchAccess cmd = %q", got)
	}
	if got := watchInsertCmd(WatchpointSpec{Kind: WatchWrite}, "*(long*)&x"); got != `-break-watch *(long*)&x` {
		t.Errorf("WatchWrite no-space cmd = %q", got)
	}

	badCases := []WatchpointSpec{
		{Expr: "counter", Width: 3, Kind: WatchWrite},
		{Expr: "", Width: 8, Kind: WatchWrite},
		{Expr: "   ", Width: 8, Kind: WatchWrite},
		{Expr: "x\nquit", Width: 8, Kind: WatchWrite},
		{Expr: "x\rquit", Width: 8, Kind: WatchWrite},
		{Expr: "x\x00", Width: 8, Kind: WatchWrite},
		{Expr: "x;y", Width: 8, Kind: WatchWrite},
		{Expr: `"x"`, Width: 8, Kind: WatchWrite},
		{Expr: "`x`", Width: 8, Kind: WatchWrite},
		{Expr: "$rsp", Width: 8, Kind: WatchWrite},
		{Expr: "*(long*)$rsp", Width: 8, Kind: WatchWrite},
	}
	for _, bad := range badCases {
		if got, err := wrapWatchExpr(bad); err == nil {
			t.Errorf("wrapWatchExpr(%+v) = %q, want error", bad, got)
		}
	}
}

func TestIsWatchpointLimitMsg(t *testing.T) {
	if !isWatchpointLimitMsg("Could not insert hardware watchpoint 5.\n") {
		t.Error("expected match for 'Could not insert hardware watchpoint'")
	}
	if !isWatchpointLimitMsg("You may have requested too many hardware breakpoints/watchpoints.\n") {
		t.Error("expected match for 'too many hardware breakpoints/watchpoints'")
	}
	if isWatchpointLimitMsg("Warning: unrelated message\n") {
		t.Error("unexpected match for unrelated warning")
	}
}
