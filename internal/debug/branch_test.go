package debug

import (
	"bytes"
	"debug/elf"
	"testing"
)

func flagsFromBits(zf, cf, sf, of, pf bool) []FlagEntry {
	return []FlagEntry{
		{Name: "CF", Set: cf},
		{Name: "PF", Set: pf},
		{Name: "ZF", Set: zf},
		{Name: "SF", Set: sf},
		{Name: "OF", Set: of},
	}
}

func TestExplainBranch(t *testing.T) {
	t.Parallel()

	rcxZero := []RegisterEntry{{Name: "RCX", Value: 0}}
	rcxNonZero := []RegisterEntry{{Name: "RCX", Value: 5}}

	cases := []struct {
		name      string
		inst      string
		flags     []FlagEntry
		regs      []RegisterEntry
		wantOK    bool
		wantTaken bool
		wantMnem  string
	}{
		{"je taken", "je 0x401020", flagsFromBits(true, false, false, false, false), nil, true, true, "je"},
		{"je not taken", "je 0x401020", flagsFromBits(false, false, false, false, false), nil, true, false, "je"},
		{"jz taken", "jz 0x401020 <lbl>", flagsFromBits(true, false, false, false, false), nil, true, true, "jz"},
		{"jne taken", "jne 0x401020", flagsFromBits(false, false, false, false, false), nil, true, true, "jne"},
		{"jnz not taken", "jnz 0x401020", flagsFromBits(true, false, false, false, false), nil, true, false, "jnz"},
		{"jc taken", "jc 0x401020", flagsFromBits(false, true, false, false, false), nil, true, true, "jc"},
		{"jb not taken", "jb 0x401020", flagsFromBits(false, false, false, false, false), nil, true, false, "jb"},
		{"jnae taken", "jnae 0x401020", flagsFromBits(false, true, false, false, false), nil, true, true, "jnae"},
		{"jnc taken", "jnc 0x401020", flagsFromBits(false, false, false, false, false), nil, true, true, "jnc"},
		{"jae not taken", "jae 0x401020", flagsFromBits(false, true, false, false, false), nil, true, false, "jae"},
		{"jnb taken", "jnb 0x401020", flagsFromBits(false, false, false, false, false), nil, true, true, "jnb"},
		{"ja taken", "ja 0x401020", flagsFromBits(false, false, false, false, false), nil, true, true, "ja"},
		{"jnbe not taken (ZF)", "jnbe 0x401020", flagsFromBits(true, false, false, false, false), nil, true, false, "jnbe"},
		{"jbe taken (CF)", "jbe 0x401020", flagsFromBits(false, true, false, false, false), nil, true, true, "jbe"},
		{"jna not taken", "jna 0x401020", flagsFromBits(false, false, false, false, false), nil, true, false, "jna"},
		{"jg taken", "jg 0x401020", flagsFromBits(false, false, false, false, false), nil, true, true, "jg"},
		{"jnle not taken (SF!=OF)", "jnle 0x401020", flagsFromBits(false, false, true, false, false), nil, true, false, "jnle"},
		{"jge taken (SF==OF)", "jge 0x401020", flagsFromBits(false, false, true, true, false), nil, true, true, "jge"},
		{"jnl not taken", "jnl 0x401020", flagsFromBits(false, false, true, false, false), nil, true, false, "jnl"},
		{"jl taken", "jl 0x401020", flagsFromBits(false, false, true, false, false), nil, true, true, "jl"},
		{"jnge not taken", "jnge 0x401020", flagsFromBits(false, false, false, false, false), nil, true, false, "jnge"},
		{"jle taken (ZF)", "jle 0x401020", flagsFromBits(true, false, false, false, false), nil, true, true, "jle"},
		{"jng taken (SF!=OF)", "jng 0x401020", flagsFromBits(false, false, false, true, false), nil, true, true, "jng"},
		{"jo taken", "jo 0x401020", flagsFromBits(false, false, false, true, false), nil, true, true, "jo"},
		{"jno taken", "jno 0x401020", flagsFromBits(false, false, false, false, false), nil, true, true, "jno"},
		{"js taken", "js 0x401020", flagsFromBits(false, false, true, false, false), nil, true, true, "js"},
		{"jns taken", "jns 0x401020", flagsFromBits(false, false, false, false, false), nil, true, true, "jns"},
		{"jp taken", "jp 0x401020", flagsFromBits(false, false, false, false, true), nil, true, true, "jp"},
		{"jpe not taken", "jpe 0x401020", flagsFromBits(false, false, false, false, false), nil, true, false, "jpe"},
		{"jnp taken", "jnp 0x401020", flagsFromBits(false, false, false, false, false), nil, true, true, "jnp"},
		{"jpo not taken", "jpo 0x401020", flagsFromBits(false, false, false, false, true), nil, true, false, "jpo"},
		{"jcxz taken", "jcxz 0x401020", nil, rcxZero, true, true, "jcxz"},
		{"jecxz not taken", "jecxz 0x401020", nil, rcxNonZero, true, false, "jecxz"},
		{"jrcxz taken", "jrcxz 0x401020", nil, rcxZero, true, true, "jrcxz"},
		{"jrcxz not taken", "jrcxz 0x401020", nil, rcxNonZero, true, false, "jrcxz"},
		{"unconditional jmp", "jmp 0x401020", nil, nil, false, false, ""},
		{"call", "call 0x401020", nil, nil, false, false, ""},
		{"mov", "mov rax, rbx", nil, nil, false, false, ""},
		{"ret", "ret", nil, nil, false, false, ""},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			info, ok := ExplainBranch(tc.inst, tc.flags, tc.regs)
			if ok != tc.wantOK {
				t.Fatalf("ok = %v, want %v (info=%+v)", ok, tc.wantOK, info)
			}
			if !ok {
				return
			}
			if info.Mnemonic != tc.wantMnem || info.Taken != tc.wantTaken {
				t.Errorf("got %+v, want mnem=%s taken=%v", info, tc.wantMnem, tc.wantTaken)
			}
			if info.Condition == "" || info.FlagState == "" {
				t.Errorf("missing condition/flagState in %+v", info)
			}
		})
	}
}

func TestParseMemoryRegionsWithGaps(t *testing.T) {
	t.Parallel()

	t.Run("full block", func(t *testing.T) {
		line := `^done,memory=[{begin="0x400000",offset="0x0000000000000000",end="0x400004",contents="7f454c46"}]`
		reg, err := parseMemoryRegion(line, 0x400000, 4)
		if err != nil {
			t.Fatalf("parseMemoryRegion: %v", err)
		}
		if !bytes.Equal(reg.Data, []byte("\x7fELF")) {
			t.Fatalf("Data = %x, want 7f454c46", reg.Data)
		}
		for i, v := range reg.Valid {
			if !v {
				t.Fatalf("Valid[%d] = false, want true", i)
			}
		}
	})

	t.Run("partial block with leading gap", func(t *testing.T) {
		line := `^done,memory=[{begin="0x3ffff0",offset="0x0000000000000010",end="0x400010",contents="7f454c46020101000000000000000000"}]`
		reg, err := parseMemoryRegion(line, 0x3ffff0, 32)
		if err != nil {
			t.Fatalf("parseMemoryRegion: %v", err)
		}
		for i := range 16 {
			if reg.Valid[i] {
				t.Fatalf("Valid[%d] = true, want false", i)
			}
		}
		for i := 16; i < 32; i++ {
			if !reg.Valid[i] {
				t.Fatalf("Valid[%d] = false, want true", i)
			}
		}
		if !bytes.Equal(reg.Data[16:20], []byte("\x7fELF")) {
			t.Fatalf("Data[16:20] = %x, want 7f454c46", reg.Data[16:20])
		}
	})

	t.Run("disjoint blocks with middle gap", func(t *testing.T) {
		line := `^done,memory=[{offset="0x0",contents="aabb"},{offset="0x4",contents="ccdd"}]`
		reg, err := parseMemoryRegion(line, 0x1000, 6)
		if err != nil {
			t.Fatalf("parseMemoryRegion: %v", err)
		}
		wantValid := []bool{true, true, false, false, true, true}
		for i, want := range wantValid {
			if reg.Valid[i] != want {
				t.Errorf("Valid[%d] = %v, want %v", i, reg.Valid[i], want)
			}
		}
		if reg.Data[0] != 0xaa || reg.Data[1] != 0xbb || reg.Data[4] != 0xcc || reg.Data[5] != 0xdd {
			t.Errorf("unexpected Data: %x", reg.Data)
		}
	})
}

func TestELFSymbolResolve(t *testing.T) {
	t.Parallel()

	es := &elfSymbols{
		isPIE: true,
		entry: 0x1000,
		segs:  []elfSeg{{vaddr: 0x1000, memsz: 0x2000}},
		syms: []elfSym{
			{name: "_start", value: 0x1000, size: 0x40},
			{name: "helper", value: 0x1040, size: 0x20},
			{name: "counter", value: 0x2000, size: 8},
		},
		byName: map[string]uint64{
			"_start":  0x1000,
			"helper":  0x1040,
			"counter": 0x2000,
		},
	}
	es.applyBias(0x555555555000)

	if got := es.resolve(0x555555555040); got != "helper" {
		t.Errorf("resolve(helper) = %q, want helper", got)
	}
	if got := es.resolve(0x555555555005); got != "_start+0x5" {
		t.Errorf("resolve(_start+0x5) = %q, want _start+0x5", got)
	}
	if got := es.resolve(1); got != "" {
		t.Errorf("resolve(1) = %q, want empty", got)
	}
	if got := es.resolve(0x7fffffffde00); got != "" {
		t.Errorf("resolve(stack) = %q, want empty", got)
	}
	if addr, ok := es.lookup("counter"); !ok || addr != 0x555555556000 {
		t.Errorf("lookup(counter) = (0x%x, %v), want (0x555555556000, true)", addr, ok)
	}
	_ = elf.ET_DYN
}

func TestELFSymbolsUnbiasedAndUnderflowGuard(t *testing.T) {
	t.Parallel()

	es := &elfSymbols{
		isPIE:  true,
		entry:  0x1000,
		segs:   []elfSeg{{vaddr: 0x1000, memsz: 0x100}},
		syms:   []elfSym{{name: "_start", value: 0x1000, size: 0x20}},
		byName: map[string]uint64{"_start": 0x1000},
	}

	if got := es.resolve(0x1000); got != "" {
		t.Errorf("unbiased resolve(0x1000) = %q, want empty", got)
	}
	if addr, ok := es.lookup("_start"); ok || addr != 0 {
		t.Errorf("unbiased lookup(_start) = (0x%x, %v), want (0, false)", addr, ok)
	}

	// Underflow runtimeEntry < entry must be ignored.
	es.applyBias(0x500)
	if _, ok := es.loadBias(); ok {
		t.Fatal("applyBias(0x500) should ignore runtimeEntry < entry")
	}
	if got := es.resolve(0x1000); got != "" {
		t.Errorf("after rejected underflow resolve(0x1000) = %q, want empty", got)
	}
}
