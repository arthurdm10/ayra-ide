package app

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFilterCommands(t *testing.T) {
	t.Parallel()

	all := Commands()
	titles := func(cs []Command) []string {
		out := make([]string, len(cs))
		for i, c := range cs {
			out[i] = c.Title
		}
		return out
	}
	got := FilterCommands(all, "")
	assert.Len(t, got, len(all), "empty query = %d commands, want %d", len(got), len(all))
	step := titles(FilterCommands(all, "step"))
	want := []string{"Step Over (ni)", "Step Into (si)", "Step Out", "Reverse Step Into (rsi)", "Reverse Step Over (rni)", "Next Lesson Step", "Previous Lesson Step"}
	require.Len(t, step, len(want), `"step" = %v, want %v`, step, want)
	for i := range want {
		assert.Equal(t, want[i], step[i], `"step"[%d]`, i)
	}
	got = FilterCommands(all, "DEBUG.STOP")
	if assert.Len(t, got, 1) {
		assert.Equal(t, CmdDebugStop, got[0].ID)
	}
	got = FilterCommands(all, "zoom out")
	if assert.Len(t, got, 1) {
		assert.Equal(t, CmdZoomOut, got[0].ID)
	}
	got = FilterCommands(all, "zzz")
	assert.Empty(t, got, `"zzz" = %v, want none`, got)
}
