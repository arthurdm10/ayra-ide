package app

import "testing"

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
	if got := FilterCommands(all, ""); len(got) != len(all) {
		t.Errorf("empty query = %d commands, want %d", len(got), len(all))
	}
	step := titles(FilterCommands(all, "step"))
	want := []string{"Step Over (ni)", "Step Into (si)", "Step Out", "Reverse Step Into (rsi)", "Reverse Step Over (rni)", "Next Lesson Step", "Previous Lesson Step"}
	if len(step) != len(want) {
		t.Fatalf(`"step" = %v, want %v`, step, want)
	}
	for i := range want {
		if step[i] != want[i] {
			t.Errorf(`"step"[%d] = %q, want %q`, i, step[i], want[i])
		}
	}
	if got := FilterCommands(all, "DEBUG.STOP"); len(got) != 1 || got[0].ID != CmdDebugStop {
		t.Errorf(`"DEBUG.STOP" = %v, want Stop only`, got)
	}
	if got := FilterCommands(all, "zoom out"); len(got) != 1 || got[0].ID != CmdZoomOut {
		t.Errorf(`"zoom out" = %v, want Zoom Out only`, got)
	}
	if got := FilterCommands(all, "zzz"); len(got) != 0 {
		t.Errorf(`"zzz" = %v, want none`, got)
	}
}
