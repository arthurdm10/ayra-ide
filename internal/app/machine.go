package app

import (
	"fmt"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/text/encoding/charmap"

	"github.com/arthurdm10/ayra-ide/internal/debug"
	"github.com/arthurdm10/ayra-ide/internal/toolchain"
)

// findQEMU returns the path of QEMU, or reports that it is missing.
func (c *Controller) findQEMU() (path string, ok bool) {
	path, err := exec.LookPath(debug.QEMU)
	if err != nil {
		c.setStatus(statusErr, "QEMU not installed")
		c.AppendLog("[qemu] a boot sector or kernel needs " + debug.QEMU + " on PATH (package qemu-system-x86, or qemu-system-x86-core on Fedora)")
		return "", false
	}
	return path, true
}

// refuseMachineLocked reports whether the project builds a program for a
// machine, which what cannot run, and says so. The caller then returns.
func (c *Controller) refuseMachineLocked(what string) bool {
	machine := c.ws.Project().Machine
	if machine == "" {
		return false
	}
	c.statusKind = statusErr
	c.statusText = "Not available for a " + machine + " project"
	c.appendLogLocked(MachineRefusal(what, machine))
	return true
}

// MachineRefusal says why what, which runs Linux programs, does not run a
// project whose machine setting is machine.
func MachineRefusal(what, machine string) string {
	return fmt.Sprintf("%s: only for Linux programs, and .ayra.json sets \"machine\": %q. Use Run or Debug", what, machine)
}

// machineSpec returns what boots br.
func machineSpec(br *toolchain.BuildResult) debug.MachineSpec {
	return debug.MachineSpec{Image: br.ImagePath}
}

// machineRunArgs returns the folder and arguments to run br in QEMU.
func machineRunArgs(br *toolchain.BuildResult) (dir string, args []string) {
	return filepath.Dir(br.BinaryPath), debug.QEMUArgs(machineSpec(br), br.BinaryPath, "")
}

// outsideProgram says where a machine is when it is not at a line of the
// program.
func outsideProgram(rip uint64) string {
	if rip >= 0xf0000 && rip <= 0xfffff {
		return "stopped in the BIOS"
	}
	return "stopped outside your program"
}

// escapeFilter removes terminal escape sequences, which the BIOS sends with the
// text it copies to the serial port. It keeps its place between two calls.
type escapeFilter struct{ state byte }

// The states of an escapeFilter: in text, after ESC, in "ESC [ ... letter", and
// before the one character that ends a sequence like "ESC ( B".
const (
	escNone = iota
	escStart
	escControl
	escOne
)

// strip removes the sequences from b, which it overwrites.
func (f *escapeFilter) strip(b []byte) []byte {
	out := b[:0]
	for _, ch := range b {
		switch f.state {
		case escNone:
			if ch == 0x1b {
				f.state = escStart
			} else {
				out = append(out, ch)
			}
		case escStart:
			switch {
			case ch == '[':
				f.state = escControl
			case strings.IndexByte("()#%", ch) >= 0:
				f.state = escOne
			default:
				f.state = escNone
			}
		case escControl:
			if ch >= 0x40 && ch <= 0x7e {
				f.state = escNone
			}
		default:
			f.state = escNone
		}
	}
	return out
}

// lowGlyphs is what a text screen shows for the codes 0 to 31.
var lowGlyphs = []rune(" ☺☻♥♦♣♠•◘○◙♂♀♪♫☼►◄↕‼¶§▬↨↑↓→←∟↔▲▼")

// ScreenLines returns the text of a machine's screen (debug.MachineState.Screen),
// one string per row without the spaces at its end, or nil without cells.
func ScreenLines(cells []uint16) []string {
	if len(cells) == 0 {
		return nil
	}
	lines := make([]string, 0, debug.ScreenRows)
	for row := range slices.Chunk(cells, debug.ScreenCols) {
		var b strings.Builder
		for _, cell := range row {
			switch ch := byte(cell); {
			case ch < ' ':
				b.WriteRune(lowGlyphs[ch])
			case ch == 0x7f:
				b.WriteRune('⌂')
			default:
				b.WriteRune(charmap.CodePage437.DecodeByte(ch))
			}
		}
		lines = append(lines, strings.TrimRight(b.String(), " "))
	}
	return lines
}

// StackPointer returns the name of the stack pointer and the size of a slot for
// debug.Snapshot.WordSize.
func StackPointer(wordSize int) (name string, size uint64) {
	switch wordSize {
	case 2:
		return "sp", 2
	case 4:
		return "esp", 4
	}
	return "rsp", 8
}
