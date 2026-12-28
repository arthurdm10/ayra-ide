package main

import (
	"bytes"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/arch/x86/xeddata"
)

func TestGenerateFromMiniFixtures(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	xedDir := filepath.Join(dir, "xed")
	require.NoError(t, os.MkdirAll(xedDir, 0o755))

	x86CSV := strings.Join([]string{
		"# comment line",
		`"MOV r64, imm64","REX.W + B8+ rd io","I","V","",""`,
		`"SHA1MSG1 xmm1, xmm2/m128","0F 38 C9 /r","V","V","SHA",""`,
		`"AESENC xmm1, xmm2/m128","66 0F 38 DC /r","V","V","AES",""`,
		`"SYSCALL","0F 05","I","V","",""`,
		`"BADMODE r32","0F FF","V","I","",""`,
		`"PSEUDOOP r32","0F FE","V","V","","pseudo"`,
		`"MOV r32, imm32alias","B8","V","V","","pseudo"`,
		`"INT 3","CC","V","V","",""`,
	}, "\n") + "\n"
	require.NoError(t, os.WriteFile(filepath.Join(dir, "x86.csv"), []byte(x86CSV), 0o644))

	x86V02CSV := strings.Join([]string{
		`"ADC r/m64, r64","ADCQ r64, r/m64","adcq r64, r/m64","REX.W + 11 /r","I","V","","","rw,r","Y","64"`,
		`"MOVQ r64, xmm/m64","MOVQ xmm/m64, r64","movq xmm/m64, r64","66 REX.W 0F 7E /r","I","V","SSE2","","w,r","","64"`,
	}, "\n") + "\n"
	require.NoError(t, os.WriteFile(filepath.Join(dir, "x86.v0.2.csv"), []byte(x86V02CSV), 0o644))

	xedWidths := "q i64 8\nzu32 u32 64\nmskw u64 8\n"
	require.NoError(t, os.WriteFile(filepath.Join(xedDir, "all-widths.txt"), []byte(xedWidths), 0o644))
	xedExt := strings.Join([]string{
		"{",
		"ICLASS: VADDPS",
		"CPL: 3",
		"CATEGORY: AVX512",
		"EXTENSION: AVX512EVEX",
		"ISA_SET: AVX512F_512",
		"REAL_OPCODE: Y",
		"PATTERN: EVV 0x58",
		"OPERANDS: REG0=ZMM_R3():w:zu32 REG1=ZMM_N3():r:zu32 REG2=ZMM_B3():r:zu32",
		"}",
		"{",
		"ICLASS: VMCALL",
		"CPL: 0",
		"CATEGORY: VTX",
		"EXTENSION: VTX",
		"ISA_SET: VTX",
		"FLAGS: MAY [ cf-mod zf-mod ]",
		"PATTERN: 0x0F 0x01",
		"OPERANDS:",
		"}",
		"{",
		"ICLASS: PUSH2",
		"CPL: 3",
		"CATEGORY: PUSH",
		"EXTENSION: APXEVEX",
		"ISA_SET: APX_F_N3",
		"REAL_OPCODE: Y",
		"PATTERN: EVV 0xFF",
		"OPERANDS: REG0=GPR64_N_NORSP():r:q REG1=GPR64_B_NORSP():r:q",
		"}",
	}, "\n") + "\n"
	require.NoError(t, os.WriteFile(filepath.Join(xedDir, "xed-extensions.txt"), []byte(xedExt), 0o644))

	out1, err := Generate(dir)
	require.NoError(t, err, "Generate(1)")
	out2, err := Generate(dir)
	require.NoError(t, err, "Generate(2)")
	require.True(t, bytes.Equal(out1, out2), "Generate output is not byte-identical across runs")

	fset := token.NewFileSet()
	_, err = parser.ParseFile(fset, "isa_table_gen.go", out1, parser.AllErrors)
	require.NoError(t, err, "generated code failed to parse: %v\n%s", err, out1)

	src := string(out1)
	for _, want := range []string{
		`"mov"`, `"adc"`, `"sha1msg1"`, `"aesenc"`, `"syscall"`,
		`"vaddps"`, `"vmcall"`, `"push2"`, `"int3"`,
		// A pseudo row is the only source of this name.
		`"pseudoop"`,
		`"SHA"`, `"AES"`, `"AVX512F_512"`, `"VTX"`, `"APX_F_N3"`,
	} {
		assert.Contains(t, src, want, "generated output missing")
	}
	for _, unwanted := range []string{`"badmode"`, `imm32alias`} {
		assert.NotContains(t, src, unwanted, "generated output should exclude")
	}
}

func TestImportXEDNormalizesUnknownKeys(t *testing.T) {
	t.Parallel()

	xedRoot := t.TempDir()
	datafiles := filepath.Join(xedRoot, "datafiles")
	avxDir := filepath.Join(datafiles, "avx512f")
	apxDir := filepath.Join(datafiles, "apx-f")
	for _, d := range []string{avxDir, apxDir} {
		require.NoError(t, os.MkdirAll(d, 0o755))
	}
	require.NoError(t, os.WriteFile(filepath.Join(datafiles, "xed-operand-width.txt"), []byte("q i64 8\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(datafiles, "xed-state-bits.txt"), []byte("mode64 LONG_MODE=1\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(datafiles, "xed-operand-element-type-enum-base.txt"), []byte("i64 INT 64\n"), 0o644))

	sample := strings.Join([]string{
		"{",
		"ICLASS: PUSH2",
		"SHORTNAME: PUSH2_CUSTOM",
		"NELEM: 1",
		"UNKNOWN_FUTURE_KEY: ignored",
		"CPL: 3",
		"CATEGORY: PUSH",
		"EXTENSION: APXEVEX",
		"ISA_SET: APX_F_N3",
		"REAL_OPCODE: Y",
		"PATTERN: EVV 0xFF mode64",
		"OPERANDS: REG0=GPR64_N_NORSP():r:q REG1=GPR64_B_NORSP():r:q",
		"}",
		"{",
		"ICLASS: SKIP_NOT_REAL",
		"REAL_OPCODE: N",
		"EXTENSION: APXEVEX",
		"PATTERN: EVV 0xFE",
		"OPERANDS:",
		"}",
	}, "\n") + "\n"
	require.NoError(t, os.WriteFile(filepath.Join(apxDir, "apx-f-isa.xed.txt"), []byte(sample), 0o644))

	outDir := filepath.Join(t.TempDir(), "xed")
	require.NoError(t, ImportXED(xedRoot, outDir), "ImportXED")

	f, err := os.Open(filepath.Join(outDir, "xed-extensions.txt"))
	require.NoError(t, err)
	defer func() { _ = f.Close() }()

	objs, err := xeddata.NewReader(f).ReadAll()
	require.NoError(t, err, "xeddata.ReadAll")
	require.Len(t, objs, 1)
	require.Equal(t, "PUSH2", objs[0].Iclass)
}

func TestISATableReproducible(t *testing.T) {
	t.Parallel()

	got, err := Generate("data")
	require.NoError(t, err, "Generate(data)")
	want, err := os.ReadFile(filepath.Join("..", "isa_table_gen.go"))
	require.NoError(t, err, "read isa_table_gen.go")
	require.True(t, bytes.Equal(got, want), "internal/lang/isa_table_gen.go is out of sync with go generate ./internal/lang")

	src := string(got)
	required := []string{
		`"mov"`, `"add"`, `"lea"`,
		`"syscall"`, `"cpuid"`, `"rdtsc"`, `"ud2"`, `"hlt"`, `"in"`, `"out"`,
		`"addps"`, `"vaddps"`, `"vpaddd"`, `"vfmadd213pd"`, `"bzhi"`,
		`"aesenc"`, `"sha1msg1"`, `"sha256rnds2"`,
		`"vpternlogd"`, `"kmovw"`,
		`"vmcall"`, `"vmlaunch"`, `"vmresume"`, `"vmxon"`, `"vmxoff"`, `"vmread"`, `"vmwrite"`,
		`"push2"`, `"pop2"`, `"jmpabs"`,
	}
	for _, mnem := range required {
		assert.Contains(t, src, mnem+": {", "isa_table_gen.go missing mnemonic %s", mnem)
	}

	assert.NotContains(t, src, "reg0", "isa_table_gen.go contains raw XED placeholder reg0/reg1")
	assert.NotContains(t, src, "reg1", "isa_table_gen.go contains raw XED placeholder reg0/reg1")

	entryBlock := func(mnem string) string {
		marker := "\t" + mnem + ": {"
		idx := strings.Index(src, marker)
		require.GreaterOrEqual(t, idx, 0, "missing entry block for %s", mnem)
		rest := src[idx:]
		end := strings.Index(rest, "\n\t},")
		if end < 0 {
			return rest
		}
		return rest[:end]
	}

	for _, base := range []string{`"add"`, `"xor"`} {
		blk := entryBlock(base)
		assert.Contains(t, blk, `Category:   "BASE"`, "%s should have Category BASE", base)
		assert.NotContains(t, blk, "APX_F", "%s should not carry APX CPUID tags", base)
		assert.NotContains(t, blk, "APXEVEX", "%s should not carry APX CPUID tags", base)
	}
	assert.Contains(t, entryBlock(`"push2"`), `"PUSH2 r64, r64"`, "push2 should format as PUSH2 r64, r64")
	vaddps := entryBlock(`"vaddps"`)
	assert.False(t, !strings.Contains(vaddps, `"zmm`) && !strings.Contains(vaddps, ` zmm`), "vaddps XED forms should contain zmm, got:\n%s", vaddps)
	movBlk := entryBlock(`"mov"`)
	intelPrefix := `IntelForms: []string{`
	iStart := strings.Index(movBlk, intelPrefix)
	require.GreaterOrEqual(t, iStart, 0, "mov missing IntelForms:\n%s", movBlk)
	firstForm := movBlk[iStart+len(intelPrefix):]
	if comma := strings.Index(firstForm, `,`); comma >= 0 {
		firstForm = firstForm[:comma]
	}
	for _, bad := range []string{"CR0", "DR0", "TR0", "Sreg", "moffs"} {
		assert.NotContains(t, firstForm, bad, "mov IntelForms[0] should be a standard GPR form")
	}
}
