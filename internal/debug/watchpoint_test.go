package debug

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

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
		assert.Equal(t, tc.want, got, "wrapWatchExpr(%+v)", tc.spec)
	}

	assert.Equal(t, `-break-watch "*(unsigned long*)&(x)"`, watchInsertCmd(WatchpointSpec{Kind: WatchWrite}, "*(unsigned long*)&(x)"), "WatchWrite cmd")
	assert.Equal(t, `-break-watch -r "*(unsigned long*)&(x)"`, watchInsertCmd(WatchpointSpec{Kind: WatchRead}, "*(unsigned long*)&(x)"), "WatchRead cmd")
	assert.Equal(t, `-break-watch -a "*(unsigned long*)&(x)"`, watchInsertCmd(WatchpointSpec{Kind: WatchAccess}, "*(unsigned long*)&(x)"), "WatchAccess cmd")
	assert.Equal(t, `-break-watch *(long*)&x`, watchInsertCmd(WatchpointSpec{Kind: WatchWrite}, "*(long*)&x"), "WatchWrite no-space cmd")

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
		got, err := wrapWatchExpr(bad)
		assert.Error(t, err, "wrapWatchExpr(%+v) = %q, want error", bad, got)
	}
}

func TestIsWatchpointLimitMsg(t *testing.T) {
	assert.True(t, isWatchpointLimitMsg("Could not insert hardware watchpoint 5.\n"), "expected match for 'Could not insert hardware watchpoint'")
	assert.True(t, isWatchpointLimitMsg("You may have requested too many hardware breakpoints/watchpoints.\n"), "expected match for 'too many hardware breakpoints/watchpoints'")
	assert.False(t, isWatchpointLimitMsg("Warning: unrelated message\n"), "unexpected match for unrelated warning")
}
