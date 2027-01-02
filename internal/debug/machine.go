package debug

import (
	"bufio"
	"bytes"
	"context"
	"debug/elf"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/arthurdm10/ayra-ide/internal/elfsafe"
)

// QEMU is the emulator that runs a MachineSpec, looked up on PATH.
const QEMU = "qemu-system-x86_64"

const (
	bootSectorAddr       = 0x7c00
	machineSocket        = "gdb.sock" // both in the build folder
	machineControlSocket = "qmp.sock"
	machineLog           = "qemu.log"
	serverExitWait       = time.Second // for a server whose connection broke to say why
)

// MachineSpec makes a session debug an emulated PC instead of a process.
type MachineSpec struct {
	// Image is the disk image the BIOS boots, in the folder of the binary; ""
	// boots the binary itself as a kernel with a PVH note.
	Image string
}

// QEMUArgs returns the arguments that boot m with its first serial port on the
// terminal serial, or on standard input and output when it is "". binaryPath is
// the kernel when m has no image. QEMU must run in the folder of the image or
// kernel: the arguments name only the file, because a comma in a folder name
// would start another option. Debugging adds to them, and Run uses them as is.
func QEMUArgs(m MachineSpec, binaryPath, serial string) []string {
	if serial == "" {
		serial = "stdio"
	}
	args := []string{
		"-nodefaults", "-no-user-config", "-accel", "tcg", "-machine", "pc,graphics=off", "-m", "128M",
		"-vga", "std", "-display", "none", "-nic", "none", "-no-reboot",
		"-device", "isa-debug-exit,iobase=0xf4,iosize=4", "-serial", serial,
	}
	if m.Image == "" {
		return append(args, "-kernel", "./"+filepath.Base(binaryPath))
	}
	// "./" also keeps QEMU from reading a protocol into the name.
	name := strings.ReplaceAll(filepath.Base(m.Image), ",", ",,")
	return append(args, "-drive", "file=./"+name+",format=raw")
}

// machineEntry returns the address where the machine starts the program.
func machineEntry(m MachineSpec, binaryPath string) (uint64, error) {
	if m.Image != "" {
		return bootSectorAddr, nil
	}
	if entry, ok := pvhEntry(binaryPath); ok {
		return entry, nil
	}
	return 0, errors.New("the kernel has no PVH note, which tells QEMU where it starts: see docs/bare-metal.md")
}

// pvhEntry returns the address in the PVH note of the ELF file path, which can
// differ from the ELF entry.
func pvhEntry(path string) (entry uint64, ok bool) {
	defer func() {
		if recover() != nil { // debug/elf panics on some malformed files
			entry, ok = 0, false
		}
	}()
	f, err := elfsafe.Open(path)
	if err != nil {
		return 0, false
	}
	defer func() { _ = f.Close() }()
	for _, p := range f.Progs {
		if p.Type != elf.PT_NOTE {
			continue
		}
		notes, err := io.ReadAll(io.LimitReader(p.Open(), 1<<16))
		if err != nil {
			continue
		}
		if entry, ok := findPVHNote(notes, f.ByteOrder); ok {
			return entry, true
		}
	}
	return 0, false
}

// findPVHNote looks for the Xen note of type 18 among ELF notes.
func findPVHNote(notes []byte, order binary.ByteOrder) (entry uint64, ok bool) {
	const xenPhys32Entry = 18
	align := func(n uint64) uint64 { return (n + 3) &^ 3 }
	for len(notes) >= 12 {
		nameLen, descLen, typ := uint64(order.Uint32(notes)), uint64(order.Uint32(notes[4:])), order.Uint32(notes[8:])
		notes = notes[12:]
		size := uint64(len(notes))
		if align(nameLen)+descLen > size {
			return 0, false
		}
		name, desc := notes[:nameLen], notes[align(nameLen):][:descLen]
		if typ == xenPhys32Entry && bytes.Equal(name, []byte("Xen\x00")) {
			switch descLen {
			case 4:
				return uint64(order.Uint32(desc)), true
			case 8:
				return order.Uint64(desc), true
			}
		}
		notes = notes[min(align(nameLen)+align(descLen), size):]
	}
	return 0, false
}

// attachMachine starts QEMU, stopped before its first instruction, and attaches
// GDB to it. runEvents then runs it to the start of the program.
func (s *gdbSession) attachMachine(ctx context.Context, qemu string, spec LaunchSpec, serial string) error {
	dir := filepath.Dir(spec.BinaryPath)
	socket, err := listenIn(dir, machineSocket)
	if err != nil {
		return fmt.Errorf("socket for GDB: %w", err)
	}
	defer func() { _ = os.Remove(filepath.Join(dir, machineSocket)) }()

	control, err := listenIn(dir, machineControlSocket)
	if err != nil {
		_ = socket.Close()
		return fmt.Errorf("socket for QEMU's control protocol: %w", err)
	}
	err = s.dialQMP(dir)
	_ = os.Remove(filepath.Join(dir, machineControlSocket))
	if err != nil {
		_, _ = socket.Close(), control.Close()
		return fmt.Errorf("connect to QEMU's control protocol: %w", err)
	}

	args := append(QEMUArgs(*spec.Machine, spec.BinaryPath, serial),
		"-no-shutdown", "-S", "-d", "cpu_reset", "-D", machineLog,
		"-chardev", "socket,id=gdb,fd=3,server=on,wait=off", "-gdb", "chardev:gdb",
		"-chardev", "socket,id=qmp,fd=4,server=on,wait=off", "-qmp", "chardev:qmp")
	cmd := exec.Command(qemu, args...)
	cmd.Dir = dir
	cmd.ExtraFiles = []*os.File{socket, control} // descriptors 3 and 4
	err = s.startServer(cmd, serial == "", s.forwardServerLog)
	_, _ = socket.Close(), control.Close() // a copy of ours would hide that QEMU has died
	if err != nil {
		_ = s.qmp.Close()
		return fmt.Errorf("start QEMU: %w", err)
	}

	s.running.Store(true)
	// GDB runs in dir, so the name is short enough for a socket address.
	if _, err := s.conn.command(ctx, "-target-select extended-remote "+machineSocket); err != nil {
		select {
		case <-s.serverGone:
			return fmt.Errorf("QEMU ended: %s", s.lastServerLine())
		case <-time.After(serverExitWait):
			return fmt.Errorf("attach to QEMU: %w", err)
		}
	}
	go s.watchServer()
	return nil
}

// listenIn returns a listening Unix socket named name in dir, which stays when
// the file is closed. QEMU gets the socket rather than its name, so GDB can
// connect before QEMU is ready.
func listenIn(dir, name string) (*os.File, error) {
	addr, done, err := socketAddr(dir, name)
	if err != nil {
		return nil, err
	}
	defer done()
	l, err := net.ListenUnix("unix", addr)
	if err != nil {
		return nil, err
	}
	l.SetUnlinkOnClose(false)
	defer func() { _ = l.Close() }()
	return l.File()
}

// dialQMP connects to the control protocol that QEMU, once it runs, serves on
// the socket in dir.
func (s *gdbSession) dialQMP(dir string) error {
	addr, done, err := socketAddr(dir, machineControlSocket)
	if err != nil {
		return err
	}
	defer done()
	conn, err := net.DialUnix("unix", nil, addr)
	if err != nil {
		return err
	}
	if _, err := io.WriteString(conn, `{"execute":"qmp_capabilities"}`+"\n"); err != nil { // QEMU reads it when it starts
		_ = conn.Close()
		return err
	}
	s.useQMP(conn)
	return nil
}

func (s *gdbSession) useQMP(conn net.Conn) {
	s.qmp, s.qmpReader = conn, bufio.NewReader(conn)
}

// machineOff reports whether the stopped machine has powered off or reset. That
// is normally a stop of its own (isShutdownStop), but not when a step or a
// breakpoint stops the machine at the same time. Only what runs the machine may
// call it.
func (s *gdbSession) machineOff() bool {
	if s.qmp == nil {
		return false
	}
	_ = s.qmp.SetDeadline(time.Now().Add(commandTimeout))
	s.qmpID++ // tells the answer from a late one to an earlier question
	if _, err := fmt.Fprintf(s.qmp, `{"execute":"query-status","id":%d}`+"\n", s.qmpID); err != nil {
		return false
	}
	for off := false; ; { // events come before the answer
		part, err := s.qmpReader.ReadString('\n')
		s.qmpLine += part
		if err != nil {
			return off // the rest of the line comes with the next question
		}
		var msg struct {
			Event string `json:"event"`
			ID    int    `json:"id"`
		}
		_ = json.Unmarshal([]byte(s.qmpLine), &msg) // others are not for us
		s.qmpLine = ""
		off = off || msg.Event == "SHUTDOWN"
		if msg.ID == s.qmpID {
			return off
		}
	}
}

// forwardServerLog emits what QEMU writes to stderr and keeps the last line.
func (s *gdbSession) forwardServerLog(r io.Reader) {
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		line := sc.Text()
		s.serverLine.Store(&line)
		s.emit(Event{Kind: EventOutput, Text: line + "\n"})
	}
	_, _ = io.Copy(io.Discard, r) // an over-long line must not block QEMU
}

func (s *gdbSession) lastServerLine() string {
	if line := s.serverLine.Load(); line != nil {
		return *line
	}
	return "it did not say why"
}

// watchServer ends GDB when QEMU ends without the session having asked, so that
// runEvents reports it. QEMU 8.2 still does so for the debug exit
// device, while version 10 stops as for any other shutdown.
func (s *gdbSession) watchServer() {
	<-s.serverGone
	if s.ended.Swap(true) || s.isDead() {
		return
	}
	s.serverQuit.Store(true)
	s.killMu.Lock()
	defer s.killMu.Unlock()
	if !s.reaping {
		killProcessGroup(s.cmd)
	}
}

// reportServerExit emits the exit of a server that ended by itself. Only
// runEvents calls it, after GDB has ended.
func (s *gdbSession) reportServerExit() {
	if !s.serverQuit.Load() {
		return
	}
	s.abandonOwnStop()
	ev := Event{Kind: EventExited, ExitCode: s.reapServer()}
	if ev.ExitCode < 0 {
		ev.Text = s.server.ProcessState.String()
	}
	s.emit(ev)
}

// isShutdownStop reports whether the *stopped record line says that the machine
// has reset or powered off, which QEMU reports as a signal.
func (s *gdbSession) isShutdownStop(line string) bool {
	return s.machineDir != "" && extractField(line, "signal-name") == "SIGQUIT"
}

// machineShutdown handles the stop line of a machine that has shut down, and
// reports whether that ends the session. After a triple fault the CPU is still
// at the instruction that caused it, so the session stays to show it. Only
// runEvents calls it.
func (s *gdbSession) machineShutdown(line string) (ended bool) {
	s.shutDown.Store(true)
	log, _ := os.ReadFile(filepath.Join(s.machineDir, machineLog))
	if bytes.Contains(log, []byte("Triple fault")) {
		s.publishStop(line, false)
		return false
	}
	s.abandonOwnStop()
	s.ended.Store(true)
	s.running.Store(false)
	ctx, cancel := context.WithTimeout(context.Background(), stopWait)
	defer cancel()
	_, _ = s.conn.command(ctx, `-interpreter-exec console "monitor quit"`)
	s.emit(Event{Kind: EventExited, ExitCode: s.reapServer()})
	_, _ = s.conn.command(ctx, "-gdb-exit")
	return true
}

// quitServer ends QEMU, by force if it does not obey; watchServer sees it go.
func (s *gdbSession) quitServer() {
	ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
	defer cancel()
	_, _ = s.conn.command(ctx, `-interpreter-exec console "monitor quit"`) // can fail because QEMU obeys
	select {
	case <-s.serverGone:
	case <-time.After(serverExitWait):
		s.killMu.Lock()
		defer s.killMu.Unlock()
		if !s.reaping && !s.serverReaped {
			killProcessGroup(s.server)
		}
	}
}

// reapServer waits, bounded, for the server to end and returns its exit status.
// Until it has ended, kill can still reach it. Only runEvents calls it.
func (s *gdbSession) reapServer() int {
	select {
	case <-s.serverGone:
	case <-time.After(stopWait):
	}
	s.killMu.Lock()
	// It has closed its output, or takes too long. The signal no longer changes
	// the status of a process that is exiting.
	killProcessGroup(s.server)
	s.serverReaped = true
	s.killMu.Unlock()
	_ = s.server.Wait()
	return s.server.ProcessState.ExitCode()
}

// startServer starts cmd, which serves the target of this session, in its own
// process group. teardown kills and reaps it. readLog gets its stderr; its
// stdout is output of the session when forward is set.
func (s *gdbSession) startServer(cmd *exec.Cmd, forward bool, readLog func(io.Reader)) error {
	configureProcessGroup(cmd)
	errR, errW, err := os.Pipe()
	if err != nil {
		return fmt.Errorf("stderr pipe: %w", err)
	}
	pipes := []*os.File{errR}
	var outR, outW *os.File
	if forward {
		if outR, outW, err = os.Pipe(); err != nil {
			_ = errR.Close()
			_ = errW.Close()
			return fmt.Errorf("stdout pipe: %w", err)
		}
		cmd.Stdout = outW
		pipes = append(pipes, outR)
	}
	cmd.Stderr = errW

	// Starting under killMu means a concurrent Stop either sees the server or
	// stops us from starting it.
	s.killMu.Lock()
	defer s.killMu.Unlock()
	gone := make(chan struct{})
	switch {
	case s.isDead():
		err = ErrNotActive
	case s.machineDir != "":
		err = startWithParent(cmd, gone)
	default:
		err = cmd.Start()
	}
	// The server holds its own copies; ours would keep the pipes from reaching
	// EOF when it exits.
	_ = errW.Close()
	if outW != nil {
		_ = outW.Close()
	}
	if err != nil {
		for _, f := range pipes {
			_ = f.Close()
		}
		return err
	}
	s.server, s.serverPipes, s.serverGone = cmd, pipes, gone
	s.serverIO.Go(func() { readLog(errR) })
	if outR != nil {
		s.serverIO.Go(func() { _, _ = io.Copy(outputWriter{s}, outR) })
	}
	go func() {
		s.serverIO.Wait()
		close(gone)
	}()
	return nil
}
