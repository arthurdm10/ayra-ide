package debug

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
)

// SIMDFormat selects how raw SIMD vector register bytes are decoded into lanes.
type SIMDFormat string

// Supported SIMD lane display and edit formats.
const (
	SIMDFmtF32 SIMDFormat = "f32"
	SIMDFmtF64 SIMDFormat = "f64"
	SIMDFmtI8  SIMDFormat = "i8"
	SIMDFmtI16 SIMDFormat = "i16"
	SIMDFmtI32 SIMDFormat = "i32"
	SIMDFmtI64 SIMDFormat = "i64"
	SIMDFmtHex SIMDFormat = "hex"
)

// Next cycles format through f32 -> f64 -> i8 -> i16 -> i32 -> i64 -> hex -> f32.
func (f SIMDFormat) Next() SIMDFormat {
	switch f {
	case SIMDFmtF32:
		return SIMDFmtF64
	case SIMDFmtF64:
		return SIMDFmtI8
	case SIMDFmtI8:
		return SIMDFmtI16
	case SIMDFmtI16:
		return SIMDFmtI32
	case SIMDFmtI32:
		return SIMDFmtI64
	case SIMDFmtI64:
		return SIMDFmtHex
	default:
		return SIMDFmtF32
	}
}

// String returns the short lowercase label for f.
func (f SIMDFormat) String() string {
	if f == "" {
		return string(SIMDFmtF32)
	}
	return string(f)
}

var (
	reUint128Hex = regexp.MustCompile(`uint128\s*=\s*(0x[0-9a-fA-F]+)`)
	reBareHex    = regexp.MustCompile(`^(0x[0-9a-fA-F]+)$`)
	reSIMDName   = regexp.MustCompile(`^(xmm|ymm|zmm)([0-9]|[12][0-9]|3[01])$`)
)

// parseSIMDHexBytes extracts a raw big-endian hex integer from a GDB 12–18
// vector register response (either `uint128 = 0x...` for xmmN or bare `0x...`
// for ymmNh/zmmNh) and converts it into a little-endian slice of wantBytes.
// Responses containing `<repeats` are rejected.
func parseSIMDHexBytes(val string, wantBytes int) ([]byte, bool) {
	if wantBytes <= 0 || val == "" || strings.Contains(val, "<repeats") {
		return nil, false
	}
	trimmed := strings.TrimSpace(val)
	var hexPart string
	if m := reUint128Hex.FindStringSubmatch(trimmed); len(m) == 2 {
		hexPart = m[1]
	} else if m := reBareHex.FindStringSubmatch(trimmed); len(m) == 2 {
		hexPart = m[1]
	} else {
		return nil, false
	}
	digits := strings.TrimPrefix(strings.TrimPrefix(hexPart, "0x"), "0X")
	wantDigits := wantBytes * 2
	if len(digits) == 0 || len(digits) > wantDigits {
		return nil, false
	}
	if len(digits) < wantDigits {
		digits = strings.Repeat("0", wantDigits-len(digits)) + digits
	}
	be, err := hex.DecodeString(digits)
	if err != nil || len(be) != wantBytes {
		return nil, false
	}
	le := make([]byte, wantBytes)
	for i := range wantBytes {
		le[i] = be[wantBytes-1-i]
	}
	return le, true
}

func simdLaneBytes(format SIMDFormat) (int, error) {
	switch format {
	case SIMDFmtI8:
		return 1, nil
	case SIMDFmtI16:
		return 2, nil
	case SIMDFmtF32, SIMDFmtI32, SIMDFmtHex:
		return 4, nil
	case SIMDFmtF64, SIMDFmtI64:
		return 8, nil
	default:
		return 0, fmt.Errorf("unknown SIMD format %q", format)
	}
}

// DecodeSIMDLanes decodes little-endian vector bytes into formatted lane strings
// for the requested SIMDFormat. Returns nil for empty data or unknown formats.
func DecodeSIMDLanes(data []byte, format SIMDFormat) []string {
	if len(data) == 0 {
		return nil
	}
	laneBytes, err := simdLaneBytes(format)
	if err != nil || len(data) < laneBytes {
		return nil
	}
	count := len(data) / laneBytes
	out := make([]string, 0, count)
	for i := range count {
		chunk := data[i*laneBytes : (i+1)*laneBytes]
		switch format {
		case SIMDFmtF32:
			v := math.Float32frombits(binary.LittleEndian.Uint32(chunk))
			out = append(out, strconv.FormatFloat(float64(v), 'g', -1, 32))
		case SIMDFmtF64:
			v := math.Float64frombits(binary.LittleEndian.Uint64(chunk))
			out = append(out, strconv.FormatFloat(v, 'g', -1, 64))
		case SIMDFmtI8:
			out = append(out, strconv.FormatInt(int64(int8(chunk[0])), 10))
		case SIMDFmtI16:
			out = append(out, strconv.FormatInt(int64(int16(binary.LittleEndian.Uint16(chunk))), 10))
		case SIMDFmtI32:
			out = append(out, strconv.FormatInt(int64(int32(binary.LittleEndian.Uint32(chunk))), 10))
		case SIMDFmtI64:
			out = append(out, strconv.FormatInt(int64(binary.LittleEndian.Uint64(chunk)), 10))
		case SIMDFmtHex:
			out = append(out, fmt.Sprintf("%08X", binary.LittleEndian.Uint32(chunk)))
		}
	}
	return out
}

// SIMDLaneCount returns the number of lanes of format in a width-byte vector
// register, or 0 for an unknown format or non-positive width.
func SIMDLaneCount(width int, format SIMDFormat) int {
	if width <= 0 {
		return 0
	}
	laneBytes, err := simdLaneBytes(format)
	if err != nil || width < laneBytes {
		return 0
	}
	return width / laneBytes
}

// SIMDLaneChanged reports whether lane in r changed relative to r.PrevBytes
// under format. When r.Changed is true but PrevBytes is shorter than the lane
// (for example, synthetic snapshots without prior bytes), every valid lane is
// treated as changed.
func SIMDLaneChanged(r SIMDRegister, format SIMDFormat, lane int) bool {
	if !r.Changed || lane < 0 {
		return false
	}
	laneBytes, err := simdLaneBytes(format)
	if err != nil {
		return false
	}
	start := lane * laneBytes
	end := start + laneBytes
	if end > len(r.Bytes) {
		return false
	}
	if end > len(r.PrevBytes) {
		return true
	}
	return !bytes.Equal(r.Bytes[start:end], r.PrevBytes[start:end])
}

// EncodeSIMDLaneExpr builds a GDB expression that writes one SIMD lane using
// its integer bit pattern (avoiding float locale/rounding drift).
func EncodeSIMDLaneExpr(reg string, width int, format SIMDFormat, lane int, raw string) (string, error) {
	norm := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(reg), "$"))
	m := reSIMDName.FindStringSubmatch(norm)
	if len(m) != 3 {
		return "", fmt.Errorf("invalid SIMD register %q", reg)
	}
	idx := m[2]
	if width != 16 && width != 32 && width != 64 {
		return "", fmt.Errorf("invalid SIMD width %d", width)
	}
	prefix := "xmm"
	switch width {
	case 32:
		prefix = "ymm"
	case 64:
		prefix = "zmm"
	}
	laneBytes, err := simdLaneBytes(format)
	if err != nil {
		return "", err
	}
	count := width / laneBytes
	if lane < 0 || lane >= count {
		return "", fmt.Errorf("lane %d out of range [0, %d) for %s%s (%s)", lane, count, prefix, idx, format)
	}
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", errors.New("lane value is empty")
	}

	var bits uint64
	switch format {
	case SIMDFmtF32:
		f, pErr := strconv.ParseFloat(raw, 32)
		if pErr != nil {
			return "", fmt.Errorf("invalid f32 value %q: %w", raw, pErr)
		}
		bits = uint64(math.Float32bits(float32(f)))
	case SIMDFmtF64:
		f, pErr := strconv.ParseFloat(raw, 64)
		if pErr != nil {
			return "", fmt.Errorf("invalid f64 value %q: %w", raw, pErr)
		}
		bits = math.Float64bits(f)
	case SIMDFmtI8, SIMDFmtI16, SIMDFmtI32, SIMDFmtI64:
		bitSize := laneBytes * 8
		if strings.HasPrefix(raw, "0x") || strings.HasPrefix(raw, "0X") {
			u, pErr := strconv.ParseUint(raw[2:], 16, bitSize)
			if pErr != nil {
				return "", fmt.Errorf("invalid %s hex value %q: %w", format, raw, pErr)
			}
			bits = u
		} else {
			sv, pErr := strconv.ParseInt(raw, 10, bitSize)
			if pErr != nil {
				u, uErr := strconv.ParseUint(raw, 10, bitSize)
				if uErr != nil {
					return "", fmt.Errorf("invalid %s value %q: %w", format, raw, pErr)
				}
				bits = u
			} else {
				mask := uint64(1)<<bitSize - 1
				if bitSize == 64 {
					mask = ^uint64(0)
				}
				bits = uint64(sv) & mask
			}
		}
	case SIMDFmtHex:
		digits := strings.TrimPrefix(strings.TrimPrefix(raw, "0x"), "0X")
		u, pErr := strconv.ParseUint(digits, 16, 32)
		if pErr != nil {
			return "", fmt.Errorf("invalid hex lane value %q: %w", raw, pErr)
		}
		bits = u
	}

	return fmt.Sprintf("$%s%s.v%d_int%d[%d]=0x%x", prefix, idx, count, laneBytes*8, lane, bits), nil
}

// simdRegPieceIndex maps GDB register numbers to SIMD bank slot + piece kind.
type simdRegPiece struct {
	num   int
	slot  int
	piece string // "xmm", "ymmh", "zmmh"
}

func buildSIMDPieces(regNames []string) []simdRegPiece {
	var out []simdRegPiece
	for i, name := range regNames {
		switch {
		case strings.HasPrefix(name, "xmm"):
			if idx, err := strconv.Atoi(strings.TrimPrefix(name, "xmm")); err == nil && idx >= 0 && idx < 32 {
				out = append(out, simdRegPiece{num: i, slot: idx, piece: "xmm"})
			}
		case strings.HasPrefix(name, "ymm") && strings.HasSuffix(name, "h"):
			if idx, err := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(name, "ymm"), "h")); err == nil && idx >= 0 && idx < 32 {
				out = append(out, simdRegPiece{num: i, slot: idx, piece: "ymmh"})
			}
		case strings.HasPrefix(name, "zmm") && strings.HasSuffix(name, "h"):
			if idx, err := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(name, "zmm"), "h")); err == nil && idx >= 0 && idx < 32 {
				out = append(out, simdRegPiece{num: i, slot: idx, piece: "zmmh"})
			}
		}
	}
	return out
}

// readSIMDRegisters reads xmm0..31, optional ymm0h..31h, and optional
// zmm0h..31h in a single MI call and assembles SIMDRegister entries.
// Caller must hold s.gatherMu.
func (s *gdbSession) readSIMDRegisters(ctx context.Context) ([]SIMDRegister, map[string][]byte) {
	pieces := buildSIMDPieces(s.regNames)
	if len(pieces) == 0 {
		return nil, nil
	}
	byNum := make(map[int]simdRegPiece, len(pieces))
	var cmd strings.Builder
	cmd.WriteString("-data-list-register-values --skip-unavailable r")
	for _, p := range pieces {
		byNum[p.num] = p
		cmd.WriteByte(' ')
		cmd.WriteString(strconv.Itoa(p.num))
	}
	rec, err := s.conn.command(ctx, cmd.String())
	if err != nil {
		return nil, nil
	}
	body, ok := extractMIList(rec.Line, "register-values")
	if !ok {
		return nil, nil
	}

	var xmm [32][]byte
	var ymmh [32][]byte
	var zmmh [32][]byte
	for _, tuple := range extractMITuples(body) {
		num, nErr := strconv.Atoi(extractField(tuple, "number"))
		if nErr != nil {
			continue
		}
		p, ok := byNum[num]
		if !ok {
			continue
		}
		val := extractField(tuple, "value")
		switch p.piece {
		case "xmm":
			if b, ok := parseSIMDHexBytes(val, 16); ok {
				xmm[p.slot] = b
			}
		case "ymmh":
			if b, ok := parseSIMDHexBytes(val, 16); ok {
				ymmh[p.slot] = b
			}
		case "zmmh":
			if b, ok := parseSIMDHexBytes(val, 32); ok {
				zmmh[p.slot] = b
			}
		}
	}

	var regs []SIMDRegister
	curMap := make(map[string][]byte, 32)
	for i := range 32 {
		if xmm[i] == nil {
			continue
		}
		var (
			name  string
			width int
			data  []byte
		)
		switch {
		case zmmh[i] != nil && ymmh[i] != nil:
			name = fmt.Sprintf("ZMM%d", i)
			width = 64
			data = make([]byte, 64)
			copy(data[0:16], xmm[i])
			copy(data[16:32], ymmh[i])
			copy(data[32:64], zmmh[i])
		case ymmh[i] != nil:
			name = fmt.Sprintf("YMM%d", i)
			width = 32
			data = make([]byte, 32)
			copy(data[0:16], xmm[i])
			copy(data[16:32], ymmh[i])
		default:
			name = fmt.Sprintf("XMM%d", i)
			width = 16
			data = xmm[i]
		}
		curMap[name] = data
		regs = append(regs, SIMDRegister{
			Name:  name,
			Width: width,
			Bytes: data,
		})
	}
	return regs, curMap
}
