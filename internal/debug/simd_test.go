package debug

import (
	"bytes"
	"encoding/binary"
	"math"
	"slices"
	"testing"
)

func TestParseSIMDHexBytes(t *testing.T) {
	// Real GDB 18.1 xmm0 raw format with uint128 = 0x... (big-endian hex integer -> little-endian bytes).
	xmmRaw := `{v8_bfloat16 = {...}, uint128 = 0x100f0e0d0c0b0a090807060504030201}`
	got, ok := parseSIMDHexBytes(xmmRaw, 16)
	want := []byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16}
	if !ok || !bytes.Equal(got, want) {
		t.Fatalf("parseSIMDHexBytes(xmm) = (%x, %v), want (%x, true)", got, ok, want)
	}

	// Short unpadded hex (left-padded with zeros before reversing to LE).
	shortRaw := `{uint128 = 0x3f800000}`
	got, ok = parseSIMDHexBytes(shortRaw, 16)
	wantShort := make([]byte, 16)
	binary.LittleEndian.PutUint32(wantShort[0:4], 0x3f800000)
	if !ok || !bytes.Equal(got, wantShort) {
		t.Fatalf("parseSIMDHexBytes(short) = (%x, %v), want (%x, true)", got, ok, wantShort)
	}

	// Real GDB 18.1 ymm0h raw format.
	ymmHRaw := `0x00000000000000000000000055667788`
	got, ok = parseSIMDHexBytes(ymmHRaw, 16)
	wantYmmH := make([]byte, 16)
	binary.LittleEndian.PutUint32(wantYmmH[0:4], 0x55667788)
	if !ok || !bytes.Equal(got, wantYmmH) {
		t.Fatalf("parseSIMDHexBytes(ymm0h) = (%x, %v), want (%x, true)", got, ok, wantYmmH)
	}

	// 32-byte zmm0h.
	zmmHRaw := `0x` + "00000000000000000000000000000000000000000000000000000000aabbccdd"
	got, ok = parseSIMDHexBytes(zmmHRaw, 32)
	wantZmmH := make([]byte, 32)
	binary.LittleEndian.PutUint32(wantZmmH[0:4], 0xaabbccdd)
	if !ok || !bytes.Equal(got, wantZmmH) {
		t.Fatalf("parseSIMDHexBytes(zmm0h) = (%x, %v), want (%x, true)", got, ok, wantZmmH)
	}

	// Reject <repeats>, empty, non-hex, and oversized hex.
	for _, bad := range []string{
		"",
		"{0 <repeats 16 times>}",
		"0xzzzz",
		"0x" + "aa" + "00000000000000000000000000000000",
	} {
		if _, ok := parseSIMDHexBytes(bad, 16); ok {
			t.Errorf("parseSIMDHexBytes(%q) succeeded, want false", bad)
		}
	}
}

func TestDecodeSIMDLanes(t *testing.T) {
	data := make([]byte, 16)
	binary.LittleEndian.PutUint32(data[0:4], math.Float32bits(1.0))
	binary.LittleEndian.PutUint32(data[4:8], math.Float32bits(-2.5))
	binary.LittleEndian.PutUint32(data[8:12], 0x11223344)
	binary.LittleEndian.PutUint32(data[12:16], 0xffffffff)

	f32 := DecodeSIMDLanes(data, SIMDFmtF32)
	if len(f32) != 4 || f32[0] != "1" || f32[1] != "-2.5" {
		t.Fatalf("f32 lanes = %v, want [1 -2.5 ...]", f32)
	}

	i32 := DecodeSIMDLanes(data, SIMDFmtI32)
	if len(i32) != 4 || i32[2] != "287454020" || i32[3] != "-1" {
		t.Fatalf("i32 lanes = %v, want [.. 287454020 -1]", i32)
	}

	hexLanes := DecodeSIMDLanes(data, SIMDFmtHex)
	if len(hexLanes) != 4 || hexLanes[0] != "3F800000" || hexLanes[2] != "11223344" {
		t.Fatalf("hex lanes = %v", hexLanes)
	}

	i8 := DecodeSIMDLanes(data, SIMDFmtI8)
	if len(i8) != 16 || i8[15] != "-1" {
		t.Fatalf("i8 lanes len=%d last=%q", len(i8), i8[len(i8)-1])
	}

	i16 := DecodeSIMDLanes(data, SIMDFmtI16)
	if len(i16) != 8 || i16[7] != "-1" {
		t.Fatalf("i16 lanes len=%d last=%q", len(i16), i16[len(i16)-1])
	}

	f64Data := make([]byte, 32)
	binary.LittleEndian.PutUint64(f64Data[0:8], math.Float64bits(3.5))
	binary.LittleEndian.PutUint64(f64Data[24:32], math.Float64bits(-0.25))
	f64 := DecodeSIMDLanes(f64Data, SIMDFmtF64)
	if len(f64) != 4 || f64[0] != "3.5" || f64[3] != "-0.25" {
		t.Fatalf("f64 lanes = %v", f64)
	}
	i64 := DecodeSIMDLanes(f64Data, SIMDFmtI64)
	if !slices.Equal(i64[:1], []string{"4615063718147915776"}) {
		t.Fatalf("i64[0] = %q", i64[0])
	}
}

func TestEncodeSIMDLaneExpr(t *testing.T) {
	got, err := EncodeSIMDLaneExpr("XMM0", 16, SIMDFmtF32, 0, "1.0")
	if err != nil || got != "$xmm0.v4_int32[0]=0x3f800000" {
		t.Fatalf("EncodeSIMDLaneExpr(f32) = (%q, %v), want $xmm0.v4_int32[0]=0x3f800000", got, err)
	}

	got, err = EncodeSIMDLaneExpr("ymm0", 32, SIMDFmtI32, 4, "0x55667788")
	if err != nil || got != "$ymm0.v8_int32[4]=0x55667788" {
		t.Fatalf("EncodeSIMDLaneExpr(ymm i32) = (%q, %v), want $ymm0.v8_int32[4]=0x55667788", got, err)
	}

	got, err = EncodeSIMDLaneExpr("zmm31", 64, SIMDFmtF64, 7, "2.5")
	wantF64 := "$zmm31.v8_int64[7]=0x4004000000000000"
	if err != nil || got != wantF64 {
		t.Fatalf("EncodeSIMDLaneExpr(zmm f64) = (%q, %v), want %q", got, err, wantF64)
	}

	got, err = EncodeSIMDLaneExpr("xmm1", 16, SIMDFmtHex, 2, "0xdeadbeef")
	if err != nil || got != "$xmm1.v4_int32[2]=0xdeadbeef" {
		t.Fatalf("EncodeSIMDLaneExpr(hex) = (%q, %v)", got, err)
	}

	// Out-of-range lane and invalid register/format rejections.
	if _, err := EncodeSIMDLaneExpr("xmm0", 16, SIMDFmtF32, 4, "1.0"); err == nil {
		t.Error("expected out-of-range lane error")
	}
	if _, err := EncodeSIMDLaneExpr("rax", 16, SIMDFmtF32, 0, "1.0"); err == nil {
		t.Error("expected invalid SIMD register error")
	}
	if _, err := EncodeSIMDLaneExpr("xmm0;quit", 16, SIMDFmtF32, 0, "1.0"); err == nil {
		t.Error("expected invalid SIMD register error for injection")
	}
	if _, err := EncodeSIMDLaneExpr("xmm0", 16, SIMDFormat("bogus"), 0, "1.0"); err == nil {
		t.Error("expected invalid format error")
	}
}
