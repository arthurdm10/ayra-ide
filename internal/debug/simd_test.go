package debug

import (
	"bytes"
	"encoding/binary"
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseSIMDHexBytes(t *testing.T) {
	// Real GDB 18.1 xmm0 raw format with uint128 = 0x... (big-endian hex integer -> little-endian bytes).
	xmmRaw := `{v8_bfloat16 = {...}, uint128 = 0x100f0e0d0c0b0a090807060504030201}`
	got, ok := parseSIMDHexBytes(xmmRaw, 16)
	want := []byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16}
	require.True(t, ok, "parseSIMDHexBytes(xmm) = (%x, %v), want (%x, true)", got, ok, want)
	require.True(t, bytes.Equal(got, want), "parseSIMDHexBytes(xmm) = (%x, %v), want (%x, true)", got, ok, want)

	// Short unpadded hex (left-padded with zeros before reversing to LE).
	shortRaw := `{uint128 = 0x3f800000}`
	got, ok = parseSIMDHexBytes(shortRaw, 16)
	wantShort := make([]byte, 16)
	binary.LittleEndian.PutUint32(wantShort[0:4], 0x3f800000)
	require.True(t, ok, "parseSIMDHexBytes(short) = (%x, %v), want (%x, true)", got, ok, wantShort)
	require.True(t, bytes.Equal(got, wantShort), "parseSIMDHexBytes(short) = (%x, %v), want (%x, true)", got, ok, wantShort)

	// Real GDB 18.1 ymm0h raw format.
	ymmHRaw := `0x00000000000000000000000055667788`
	got, ok = parseSIMDHexBytes(ymmHRaw, 16)
	wantYmmH := make([]byte, 16)
	binary.LittleEndian.PutUint32(wantYmmH[0:4], 0x55667788)
	require.True(t, ok, "parseSIMDHexBytes(ymm0h) = (%x, %v), want (%x, true)", got, ok, wantYmmH)
	require.True(t, bytes.Equal(got, wantYmmH), "parseSIMDHexBytes(ymm0h) = (%x, %v), want (%x, true)", got, ok, wantYmmH)

	// 32-byte zmm0h.
	zmmHRaw := `0x` + "00000000000000000000000000000000000000000000000000000000aabbccdd"
	got, ok = parseSIMDHexBytes(zmmHRaw, 32)
	wantZmmH := make([]byte, 32)
	binary.LittleEndian.PutUint32(wantZmmH[0:4], 0xaabbccdd)
	require.True(t, ok, "parseSIMDHexBytes(zmm0h) = (%x, %v), want (%x, true)", got, ok, wantZmmH)
	require.True(t, bytes.Equal(got, wantZmmH), "parseSIMDHexBytes(zmm0h) = (%x, %v), want (%x, true)", got, ok, wantZmmH)

	// Reject <repeats>, empty, non-hex, and oversized hex.
	for _, bad := range []string{
		"",
		"{0 <repeats 16 times>}",
		"0xzzzz",
		"0x" + "aa" + "00000000000000000000000000000000",
	} {
		_, ok := parseSIMDHexBytes(bad, 16)
		assert.False(t, ok, "parseSIMDHexBytes(%q) succeeded, want false", bad)
	}
}

func TestDecodeSIMDLanes(t *testing.T) {
	data := make([]byte, 16)
	binary.LittleEndian.PutUint32(data[0:4], math.Float32bits(1.0))
	binary.LittleEndian.PutUint32(data[4:8], math.Float32bits(-2.5))
	binary.LittleEndian.PutUint32(data[8:12], 0x11223344)
	binary.LittleEndian.PutUint32(data[12:16], 0xffffffff)

	f32 := DecodeSIMDLanes(data, SIMDFmtF32)
	require.Len(t, f32, 4, "f32 lanes")
	require.Equal(t, "1", f32[0], "f32 lanes")
	require.Equal(t, "-2.5", f32[1], "f32 lanes")

	i32 := DecodeSIMDLanes(data, SIMDFmtI32)
	require.Len(t, i32, 4, "i32 lanes")
	require.Equal(t, "287454020", i32[2], "i32 lanes")
	require.Equal(t, "-1", i32[3], "i32 lanes")

	hexLanes := DecodeSIMDLanes(data, SIMDFmtHex)
	require.Len(t, hexLanes, 4)
	require.Equal(t, "3F800000", hexLanes[0])
	require.Equal(t, "11223344", hexLanes[2])

	i8 := DecodeSIMDLanes(data, SIMDFmtI8)
	require.Len(t, i8, 16, "i8 lanes")
	require.Equal(t, "-1", i8[15], "i8 lanes")

	i16 := DecodeSIMDLanes(data, SIMDFmtI16)
	require.Len(t, i16, 8, "i16 lanes")
	require.Equal(t, "-1", i16[7], "i16 lanes")

	f64Data := make([]byte, 32)
	binary.LittleEndian.PutUint64(f64Data[0:8], math.Float64bits(3.5))
	binary.LittleEndian.PutUint64(f64Data[24:32], math.Float64bits(-0.25))
	f64 := DecodeSIMDLanes(f64Data, SIMDFmtF64)
	require.Len(t, f64, 4, "f64 lanes")
	require.Equal(t, "3.5", f64[0], "f64 lanes")
	require.Equal(t, "-0.25", f64[3], "f64 lanes")
	i64 := DecodeSIMDLanes(f64Data, SIMDFmtI64)
	require.Equal(t, []string{"4615063718147915776"}, i64[:1], "i64[0]")
}

func TestEncodeSIMDLaneExpr(t *testing.T) {
	got, err := EncodeSIMDLaneExpr("XMM0", 16, SIMDFmtF32, 0, "1.0")
	require.NoError(t, err)
	require.Equal(t, "$xmm0.v4_int32[0]=0x3f800000", got)

	got, err = EncodeSIMDLaneExpr("ymm0", 32, SIMDFmtI32, 4, "0x55667788")
	require.NoError(t, err, "EncodeSIMDLaneExpr(ymm i32)")
	require.Equal(t, "$ymm0.v8_int32[4]=0x55667788", got, "EncodeSIMDLaneExpr(ymm i32)")

	got, err = EncodeSIMDLaneExpr("zmm31", 64, SIMDFmtF64, 7, "2.5")
	wantF64 := "$zmm31.v8_int64[7]=0x4004000000000000"
	require.NoError(t, err, "EncodeSIMDLaneExpr(zmm f64)")
	require.Equal(t, wantF64, got, "EncodeSIMDLaneExpr(zmm f64)")

	got, err = EncodeSIMDLaneExpr("xmm1", 16, SIMDFmtHex, 2, "0xdeadbeef")
	require.NoError(t, err)
	require.Equal(t, "$xmm1.v4_int32[2]=0xdeadbeef", got)

	// Out-of-range lane and invalid register/format rejections.
	_, err = EncodeSIMDLaneExpr("xmm0", 16, SIMDFmtF32, 4, "1.0")
	assert.Error(t, err, "expected out-of-range lane error")
	_, err = EncodeSIMDLaneExpr("rax", 16, SIMDFmtF32, 0, "1.0")
	assert.Error(t, err, "expected invalid SIMD register error")
	_, err = EncodeSIMDLaneExpr("xmm0;quit", 16, SIMDFmtF32, 0, "1.0")
	assert.Error(t, err, "expected invalid SIMD register error for injection")
	_, err = EncodeSIMDLaneExpr("xmm0", 16, SIMDFormat("bogus"), 0, "1.0")
	assert.Error(t, err, "expected invalid format error")
}

func TestSIMDLaneChanged(t *testing.T) {
	prev := make([]byte, 16)
	cur := make([]byte, 16)
	binary.LittleEndian.PutUint32(cur[4:8], math.Float32bits(3.5))

	assert.Equal(t, 4, SIMDLaneCount(16, SIMDFmtF32))
	assert.Equal(t, 16, SIMDLaneCount(16, SIMDFmtI8))
	assert.Equal(t, 0, SIMDLaneCount(16, SIMDFormat("bogus")))
	assert.Equal(t, 0, SIMDLaneCount(0, SIMDFmtF32))

	unchanged := SIMDRegister{Name: "XMM0", Width: 16, Bytes: cur, PrevBytes: cur, Changed: false}
	assert.False(t, SIMDLaneChanged(unchanged, SIMDFmtF32, 1))

	changed := SIMDRegister{Name: "XMM0", Width: 16, Bytes: cur, PrevBytes: prev, Changed: true}
	assert.False(t, SIMDLaneChanged(changed, SIMDFmtF32, 0))
	assert.True(t, SIMDLaneChanged(changed, SIMDFmtF32, 1))
	assert.False(t, SIMDLaneChanged(changed, SIMDFmtF32, 2))
	assert.False(t, SIMDLaneChanged(changed, SIMDFmtF32, 3))
	assert.False(t, SIMDLaneChanged(changed, SIMDFmtF32, -1))
	assert.False(t, SIMDLaneChanged(changed, SIMDFmtF32, 4))
	assert.False(t, SIMDLaneChanged(changed, SIMDFormat("bogus"), 1))

	for _, f := range []SIMDFormat{SIMDFmtF64, SIMDFmtI8, SIMDFmtI16, SIMDFmtI32, SIMDFmtI64, SIMDFmtHex} {
		count := SIMDLaneCount(16, f)
		anyChanged := false
		for i := range count {
			if SIMDLaneChanged(changed, f, i) {
				anyChanged = true
			}
		}
		assert.True(t, anyChanged, "expected at least one changed lane for format %s", f)
	}
	assert.True(t, SIMDLaneChanged(changed, SIMDFmtF64, 0))
	assert.False(t, SIMDLaneChanged(changed, SIMDFmtF64, 1))

	// Synthetic snapshot with Changed=true and no PrevBytes treats valid lanes as changed.
	noPrev := SIMDRegister{Name: "XMM0", Width: 16, Bytes: cur, Changed: true}
	assert.True(t, SIMDLaneChanged(noPrev, SIMDFmtF32, 0))
	assert.True(t, SIMDLaneChanged(noPrev, SIMDFmtF32, 3))
	assert.False(t, SIMDLaneChanged(noPrev, SIMDFmtF32, 4))
}
