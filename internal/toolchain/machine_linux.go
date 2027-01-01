package toolchain

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

const (
	sectorSize = 512
	floppySize = 1474560 // 1.44 MB, so that the BIOS finds the sectors after the program
)

// bootSectorScript puts code and data in one segment at the address the BIOS
// loads the first sector to. It is not marked writable, which nothing enforces
// without an operating system: ld warns about segments that are writable and
// executable.
const bootSectorScript = `PHDRS { image PT_LOAD FLAGS(5); }
SECTIONS
{
  . = 0x7c00;
  .text : { *(.text .text.*) *(.rodata .rodata.*) *(.data .data.*) } :image
  .bss : { *(.bss .bss.*) *(COMMON) } :image
  /DISCARD/ : { *(.note.gnu.*) *(.comment) *(.eh_frame) }
}
`

// kernelScript loads a kernel at 1 MiB, above the memory of the BIOS.
const kernelScript = `ENTRY(_start)
PHDRS
{
  text PT_LOAD FLAGS(5);
  data PT_LOAD FLAGS(6);
  note PT_NOTE FLAGS(4);
}
SECTIONS
{
  . = 0x100000;
  .note.pvh : { KEEP(*(.note.pvh)) } :text :note
  .text : { *(.text .text.*) } :text
  .rodata : { *(.rodata .rodata.*) } :text
  . = ALIGN(0x1000);
  .data : { *(.data .data.*) } :data
  .bss : { *(.bss .bss.*) *(COMMON) } :data
  /DISCARD/ : { *(.note.gnu.*) *(.comment) *(.eh_frame) }
}
`

// machineLinkArgs returns the arguments that link for machine with Ayra's linker
// script, which it writes to workDir, or none when extra names a script.
func machineLinkArgs(machine, workDir string, extra []string) ([]string, error) {
	if hasLinkerScript(extra) {
		return nil, nil
	}
	var args []string
	script := kernelScript
	if machine == MachineBootSector {
		script = bootSectorScript
		args = []string{"-e", "0x7c00"} // whatever the program calls its first line
	}
	path := filepath.Join(workDir, "machine.ld")
	if err := os.WriteFile(path, []byte(script), 0o600); err != nil {
		return nil, fmt.Errorf("write linker script: %w", err)
	}
	return append(args, "-T", path), nil
}

// hasLinkerScript reports whether the ld arguments args name a linker script.
func hasLinkerScript(args []string) bool {
	for _, arg := range args {
		if arg == "--script" || strings.HasPrefix(arg, "--script=") {
			return true
		}
		// -Ttext, -Tdata, -Tbss and their -segment forms set an address.
		if rest, ok := strings.CutPrefix(arg, "-T"); ok && !sectionAddressFlag.MatchString(rest) {
			return true
		}
	}
	return false
}

var sectionAddressFlag = regexp.MustCompile(`^(text|data|bss|text-segment|rodata-segment|ldata-segment)(=|$)`)

// flattenImage writes the disk image of the linked boot sector binPath to
// workDir and returns its path and what to tell the user about it.
func flattenImage(ctx context.Context, workDir, binPath string) (path, log string, err error) {
	path = filepath.Join(workDir, "boot.img")
	out, err := exec.CommandContext(ctx, "objcopy", "-O", "binary", binPath, path).CombinedOutput()
	log = string(out)
	if err != nil {
		return "", log, fmt.Errorf("objcopy: %w", err)
	}
	// Not read whole: a project's linker script can spread it over gigabytes.
	sector, size, err := readFirstSector(path)
	if err != nil {
		return "", log, fmt.Errorf("read boot image: %w", err)
	}
	if !bytes.HasSuffix(sector, []byte{0x55, 0xaa}) || len(sector) < sectorSize {
		err = errors.New("the BIOS will not boot this: bytes 510 and 511 must be 55 AA")
		return "", log + err.Error() + "\n", err
	}
	if more := size - sectorSize; more > 0 {
		log += fmt.Sprintf("the BIOS loads only the first %d bytes: load the other %d bytes with int 0x13\n", sectorSize, more)
	}
	if err := os.Truncate(path, max(floppySize, (size+sectorSize-1)/sectorSize*sectorSize)); err != nil {
		return "", log, fmt.Errorf("pad boot image: %w", err)
	}
	return path, log, nil
}

// readFirstSector returns the first sector of the file path, shorter when the
// file is, and the size of the file.
func readFirstSector(path string) (sector []byte, size int64, err error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return nil, 0, err
	}
	sector, err = io.ReadAll(io.LimitReader(f, sectorSize))
	return sector, info.Size(), err
}

var nasmOrgError = regexp.MustCompile("(?i)found `org\\b|directive \\[org\\]")

// orgHint returns the line to add to the NASM output log when it rejects `org`,
// which its ELF output does not know and most boot sector tutorials use.
func orgHint(log string) string {
	if !nasmOrgError.MatchString(log) {
		return ""
	}
	return "remove `org`: Ayra links boot sectors at 0x7c00\n"
}
