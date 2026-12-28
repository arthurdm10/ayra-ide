package debug

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestParseTypedStep(t *testing.T) {
	for cmd, want := range map[string]struct{ mi, count string }{
		"stepi":       {stepInsn, ""},
		"si&":         {stepInsn, ""},
		"stepi 5":     {stepInsn, "5"},
		"si $rcx &":   {stepInsn, "$rcx"},
		"nexti\t2*3&": {nextInsn, "2*3"},
		"ni$rcx":      {nextInsn, "$rcx"},
	} {
		mi, count, ok := parseTypedStep(cmd)
		assert.True(t, ok, cmd)
		assert.Equal(t, want.mi, mi, cmd)
		assert.Equal(t, want.count, count, cmd)
	}
	for _, cmd := range []string{"step 5", "s", "next", "reverse-stepi 5", "rsi 5", "with print pretty -- stepi 5", "thread apply all si 5", "stepi-mine 5"} {
		_, _, ok := parseTypedStep(cmd)
		assert.False(t, ok, cmd)
	}
}

func TestClassifyInsn(t *testing.T) {
	for name, tc := range map[string]struct {
		insn         []byte
		flags, moves bool
	}{
		"pushfq":         {[]byte{0x9c}, true, true},
		"popfw":          {[]byte{0x66, 0x9d}, true, true},
		"iretq":          {[]byte{0x48, 0xcf}, true, true},
		"mov":            {[]byte{0x48, 0x89, 0xc8}, false, false},
		"inc":            {[]byte{0x48, 0xff, 0xc0}, false, false},
		"push mem":       {[]byte{0xff, 0x30}, false, false},
		"call rel":       {[]byte{0xe8, 0, 0, 0, 0}, false, true},
		"call reg":       {[]byte{0xff, 0xd0}, false, true},
		"notrack jmp r8": {[]byte{0x3e, 0x41, 0xff, 0xe0}, false, true},
		"ret":            {[]byte{0xc3}, false, true},
		"jne near":       {[]byte{0x0f, 0x85, 0, 0, 0, 0}, false, true},
		"syscall":        {[]byte{0x0f, 0x05}, false, true},
		"cmovne":         {[]byte{0x48, 0x0f, 0x45, 0xc1}, false, false},
		"vmovdqu":        {[]byte{0xc5, 0xfe, 0x6f, 0x07}, false, false},
		"nothing":        {nil, false, true},
	} {
		flags, moves := classifyInsn(tc.insn)
		assert.Equal(t, tc.flags, flags, name)
		assert.Equal(t, tc.moves, moves, name)
	}
}

func TestInsnsToStepOver(t *testing.T) {
	for name, tc := range map[string]struct {
		insn      []byte
		call, rep bool
	}{
		"call rel":      {[]byte{0xe8, 0, 0, 0, 0}, true, false},
		"call reg":      {[]byte{0xff, 0xd0}, true, false},
		"call r8":       {[]byte{0x41, 0xff, 0xd0}, true, false},
		"call far":      {[]byte{0xff, 0x18}, true, false},
		"jmp reg":       {[]byte{0xff, 0xe0}, false, false},
		"push mem":      {[]byte{0xff, 0x30}, false, false},
		"push":          {[]byte{0x50}, false, false},
		"syscall":       {[]byte{0x0f, 0x05}, false, false},
		"rep stosb":     {[]byte{0xf3, 0xaa}, false, true},
		"rep movsq":     {[]byte{0xf3, 0x48, 0xa5}, false, true},
		"repne scasb":   {[]byte{0xf2, 0xae}, false, true},
		"rep insw":      {[]byte{0x66, 0xf3, 0x6d}, false, true},
		"stosb":         {[]byte{0xaa}, false, false},
		"pause":         {[]byte{0xf3, 0x90}, false, false},
		"rep ret":       {[]byte{0xf3, 0xc3}, false, false},
		"endbr64":       {[]byte{0xf3, 0x0f, 0x1e, 0xfa}, false, false},
		"test al, imm8": {[]byte{0xa8, 0xf3}, false, false},
		"nothing":       {nil, false, false},
	} {
		assert.Equal(t, tc.call, isCall(tc.insn), name)
		assert.Equal(t, tc.rep, isRepString(tc.insn), name)
	}
}
