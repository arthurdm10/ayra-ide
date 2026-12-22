package debug

import (
	"slices"
	"testing"
)

func TestControlRegisterSummary(t *testing.T) {
	tests := []struct {
		reg   int // index into DecodeFPControl's result
		value uint64
		want  string
	}{
		{0, 0x1f80, "IM DM ZM OM UM PM RC=nearest"},
		{0, 0xffff, "IE DE ZE OE UE PE DAZ IM DM ZM OM UM PM RC=zero FZ"},
		{0, 0x5f80, "IM DM ZM OM UM PM RC=up"},
		{1, 0x037f, "IM DM ZM OM UM PM PC=64-bit RC=nearest"},
		{1, 0x0e7f, "IM DM ZM OM UM PM PC=53-bit RC=zero"},
		{2, 0x0000, "TOP=0"},
		{2, 0x3800, "TOP=7"},
		{2, 0x4500, "C0 C2 TOP=0 C3"},
	}
	for _, tt := range tests {
		var v [3]uint64
		v[tt.reg] = tt.value
		r := DecodeFPControl(v[0], v[1], v[2], [3]uint64{}, false)[tt.reg]
		if got := r.Summary(); got != tt.want {
			t.Errorf("%s 0x%x Summary = %q, want %q", r.Name, tt.value, got, tt.want)
		}
	}
}

func TestDecodeFPControlChanged(t *testing.T) {
	regs := DecodeFPControl(0x5f80, 0x37f, 0x3800, [3]uint64{0x1f80, 0x37f, 0}, true)
	changed := func(r ControlRegister) (names []string) {
		for _, f := range r.Fields {
			if f.Changed {
				names = append(names, f.Name+"="+f.Text)
			}
		}
		return names
	}
	for i, want := range []struct {
		changed bool
		fields  []string
	}{{true, []string{"RC=up"}}, {false, nil}, {true, []string{"TOP=7"}}} {
		if regs[i].Changed != want.changed || !slices.Equal(changed(regs[i]), want.fields) {
			t.Errorf("%s changed=%v %v, want %v %v", regs[i].Name, regs[i].Changed, changed(regs[i]), want.changed, want.fields)
		}
	}
	for _, r := range DecodeFPControl(0x5f80, 0x37f, 0x3800, [3]uint64{}, false) {
		if r.Changed || changed(r) != nil {
			t.Errorf("%s marked changed without a previous stop", r.Name)
		}
	}
}

func TestDecodeFPControlOrder(t *testing.T) {
	regs := DecodeFPControl(0, 0, 0, [3]uint64{}, false)
	var names []string
	for _, r := range regs {
		names = append(names, r.Name)
	}
	if !slices.Equal(names, []string{"MXCSR", "FCW", "FSW"}) {
		t.Fatalf("names = %v", names)
	}
	f := regs[0].Fields
	if len(f) != 15 || f[0].Name != "IE" || f[14].Name != "FZ" {
		t.Fatalf("MXCSR fields = %v", f)
	}
}
