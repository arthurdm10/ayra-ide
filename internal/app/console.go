package app

import (
	"errors"
	"os"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/arthurdm10/ayra-ide/internal/pty"
)

const (
	programPrefix       = "│ "
	maxProgramLineRunes = 4096
	consoleReadSize     = 4096
	consoleDrainTimeout = 2 * time.Second
	// consoleWriteTimeout bounds a write to a program that stopped reading
	// stdin once the pty buffer is full, so the UI thread never stalls.
	consoleWriteTimeout = 250 * time.Millisecond
	tabWidth            = 8
)

// ErrNoProgram reports console input sent while no Run or Debug session has
// a terminal to receive it.
var ErrNoProgram = errors.New("no program is running")

// consoleSession is the pseudo-terminal of one Run or Debug session. The
// program holds the slave; the controller reads output from the master.
type consoleSession struct {
	master, slave *os.File
	done          chan struct{} // closed when the pump exits
	// machine marks the serial port of an emulated machine, which sends escape
	// sequences and expects Enter as a carriage return.
	machine bool
}

// openConsole opens a pty and starts pumping its output into the log. It
// must be called from a goroutine tracked by c.wg. Every session it returns
// must be passed to endConsole exactly once.
func (c *Controller) openConsole(machine bool) (*consoleSession, error) {
	master, slave, err := pty.Open()
	if err != nil {
		return nil, err
	}
	cs := &consoleSession{master: master, slave: slave, done: make(chan struct{}), machine: machine}
	c.wg.Go(func() { c.pumpConsole(cs) })
	return cs, nil
}

// pumpConsole copies program output from the master into the log until the
// read fails: EIO once every slave is closed, or os.ErrClosed after
// endConsole gave up waiting.
func (c *Controller) pumpConsole(cs *consoleSession) {
	defer close(cs.done)
	buf := make([]byte, consoleReadSize)
	var carry []byte // incomplete UTF-8 sequence from the previous read
	var escapes escapeFilter
	for {
		n, err := cs.master.Read(buf)
		data := buf[:n]
		if cs.machine {
			data = escapes.strip(data)
		}
		if len(carry) > 0 {
			data = append(carry, data...)
		}
		cut := len(data)
		if err == nil {
			cut = completeRunePrefix(data)
		}
		if cut > 0 {
			c.appendProgramOutput(string(data[:cut]))
		}
		carry = append(carry[:0:0], data[cut:]...)
		if err != nil {
			return
		}
	}
}

// completeRunePrefix returns the length of b without a trailing UTF-8
// sequence that is still incomplete. Invalid bytes count as complete.
func completeRunePrefix(b []byte) int {
	for i := len(b) - 1; i >= 0 && i >= len(b)-utf8.UTFMax; i-- {
		if utf8.RuneStart(b[i]) {
			if utf8.FullRune(b[i:]) {
				return len(b)
			}
			return i
		}
	}
	return len(b)
}

// endConsole waits for the echo of typed input and closes the slave, so the
// pump drains the remaining output and hits EIO. It waits up to
// consoleDrainTimeout for that (a stray process may still hold the slave), then
// closes the master. Never call it with c.mu held: the pump needs the lock to
// append output. A nil cs is a no-op.
func (c *Controller) endConsole(cs *consoleSession) {
	if cs == nil {
		return
	}
	pty.FlushEcho(cs.slave)
	_ = cs.slave.Close()
	select {
	case <-cs.done:
	case <-time.After(consoleDrainTimeout):
	}
	_ = cs.master.Close()
}

// appendProgramOutput logs program output, one "│ " line per program line.
// A chunk not ending in "\n" leaves its last line open so the next chunk
// continues it (prompts without a newline show as soon as they are written);
// any AppendLog closes it, and an open line never grows past 4,096 runes
// (more text starts a new line).
func (c *Controller) appendProgramOutput(chunk string) {
	chunk = strings.ReplaceAll(chunk, "\r", "")
	if chunk == "" {
		return
	}
	c.mu.Lock()
	segs := strings.Split(chunk, "\n")
	for i, seg := range segs {
		final := i == len(segs)-1
		if final && seg == "" {
			break // the chunk ended with a newline
		}
		c.appendProgramSegmentLocked(seg)
		if !final {
			c.progLineOpen = false
		}
	}
	c.trimLogsLocked()
	c.mu.Unlock()

	c.notify()
}

func (c *Controller) appendProgramSegmentLocked(seg string) {
	col := 0
	if c.progLineOpen {
		col = utf8.RuneCountInString(c.logs[len(c.logs)-1][len(programPrefix):])
	}
	seg = expandTabs(seg, col)
	for {
		if !c.progLineOpen {
			c.logs = append(c.logs, programPrefix)
			c.progLineOpen = true
		}
		last := &c.logs[len(c.logs)-1]
		room := maxProgramLineRunes - utf8.RuneCountInString((*last)[len(programPrefix):])
		if utf8.RuneCountInString(seg) <= room {
			*last += seg
			return
		}
		cut := len(seg)
		n := 0
		for i := range seg {
			if n == room {
				cut = i
				break
			}
			n++
		}
		*last += seg[:cut]
		c.progLineOpen = false
		if seg = seg[cut:]; seg == "" {
			return
		}
	}
}

// SendConsoleInput writes line and a newline to the running program's
// terminal. It returns ErrNoProgram when no Run or Debug session is active.
func (c *Controller) SendConsoleInput(line string) error {
	return c.writeConsole(line + "\n")
}

// SendConsoleEOF sends end-of-file (Ctrl+D) to the running program, so a
// pending read returns 0 bytes. It returns ErrNoProgram when no Run or Debug
// session is active.
func (c *Controller) SendConsoleEOF() error {
	return c.writeConsole("\x04")
}

func (c *Controller) writeConsole(s string) error {
	c.mu.Lock()
	cs := c.console
	c.mu.Unlock()
	if cs == nil {
		return ErrNoProgram
	}
	if cs.machine {
		s = strings.ReplaceAll(s, "\n", "\r")
	}
	_ = cs.master.SetWriteDeadline(time.Now().Add(consoleWriteTimeout))
	_, err := cs.master.WriteString(s)
	if errors.Is(err, os.ErrClosed) {
		err = ErrNoProgram // the session ended meanwhile
	}
	return err
}

// expandTabs replaces each tab with spaces up to the next 8-column stop,
// counting from col, because console fonts have no tab glyph.
func expandTabs(s string, col int) string {
	if !strings.Contains(s, "\t") {
		return s
	}
	var b strings.Builder
	for _, r := range s {
		if r == '\t' {
			n := tabWidth - col%tabWidth
			b.WriteString(strings.Repeat(" ", n))
			col += n
			continue
		}
		b.WriteRune(r)
		col++
	}
	return b.String()
}
