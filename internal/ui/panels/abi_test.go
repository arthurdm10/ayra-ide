package panels

import (
	"strings"
	"testing"

	"asm-ide/internal/app"
	"asm-ide/internal/debug"
)

func abiTestSnap(check bool, vs ...debug.ABIViolation) app.StateSnapshot {
	return app.StateSnapshot{
		ABICheck: check,
		Debug:    debug.Snapshot{ABI: debug.ABIReport{Checked: true, Violations: vs}},
	}
}

func TestABIBannerShownOnlyWithViolations(t *testing.T) {
	ts := newTestShell(t, nil)
	v := debug.ABIViolation{Kind: debug.ABIClobber, Register: "rbx", Message: "callee-saved rbx changed across \"call f\" at 0x401000: 0x1 -> 0x2"}

	draw := func(vs []debug.ABIViolation) int {
		ts.ops.Reset()
		gtx := newTestLayoutContext(&ts.ops, &ts.router, ts.w, ts.h)
		return ts.shell.layoutABIBanner(gtx, vs).Size.Y
	}

	if got := abiBannerViolations(abiTestSnap(true, v)); len(got) != 1 {
		t.Fatalf("abiBannerViolations with check on = %+v, want the violation", got)
	}
	if got := abiBannerViolations(abiTestSnap(false, v)); got != nil {
		t.Fatalf("abiBannerViolations with check off = %+v, want nil", got)
	}
	if got := abiBannerViolations(abiTestSnap(true)); got != nil {
		t.Fatalf("abiBannerViolations without violations = %+v, want nil", got)
	}
	if h := draw([]debug.ABIViolation{v}); h == 0 {
		t.Fatal("banner drew nothing for one violation")
	}
	if h := draw(nil); h != 0 {
		t.Fatalf("banner height = %d with no violations, want 0", h)
	}
	if got := abiBannerTitle([]debug.ABIViolation{v}); !strings.HasPrefix(got, "⚠ ABI") {
		t.Fatalf("abiBannerTitle = %q, want prefix %q", got, "⚠ ABI")
	}
}
