package panels

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/debug"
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

	got := abiBannerViolations(abiTestSnap(true, v))
	require.Len(t, got, 1, "abiBannerViolations with check on = %+v, want the violation", got)
	require.Nil(t, abiBannerViolations(abiTestSnap(false, v)), "abiBannerViolations with check off")
	require.Nil(t, abiBannerViolations(abiTestSnap(true)), "abiBannerViolations without violations")
	require.NotEqual(t, 0, draw([]debug.ABIViolation{v}), "banner drew nothing for one violation")
	h := draw(nil)
	require.Equal(t, 0, h, "banner height = %d with no violations, want 0", h)
	require.Equal(t, "ABI violation", abiBannerTitle([]debug.ABIViolation{v}), "abiBannerTitle")
}
