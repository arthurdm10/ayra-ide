package debug

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
)

// miMaxLine bounds what is kept of one MI line. The rest of a longer one is
// read and thrown away, so that it does not end the session.
const miMaxLine = 1 << 20

// errMILineTooLong fails a command whose answer is longer than miMaxLine. It is
// not an MIError: GDB accepted the command.
var errMILineTooLong = errors.New("the answer from GDB is too long")

// miRecord is one parsed GDB/MI output record.
type miRecord struct {
	Token int    // 0 when absent
	Kind  byte   // '^' result, '*' exec-async, '=' notify, '~' console, '@' target, '&' log
	Class string // "done", "running", "error", "stopped", ...; "" for stream records
	Line  string // the full raw line (without the line terminator), for extractField
	Text  string // unquoted payload of stream records
	Long  bool   // the line was longer than miMaxLine, and Line is its start
}

// MIError is a GDB `^error` result. It is exported so callers can show GDB's
// own message to the user via errors.AsType[*MIError].
type MIError struct{ Msg string }

// Error returns GDB's own message so it can be shown to the user verbatim.
func (e *MIError) Error() string { return e.Msg }

// parseMILine parses one MI output line. It reports false for the "(gdb)"
// prompt, blank lines, and anything that is not a recognised record.
func parseMILine(line string) (miRecord, bool) {
	line = strings.TrimRight(line, "\r\n")
	if strings.TrimSpace(line) == "" || strings.HasPrefix(line, "(gdb)") {
		return miRecord{}, false
	}
	rec := miRecord{Line: line}
	digits := 0
	for digits < len(line) && line[digits] >= '0' && line[digits] <= '9' {
		digits++
	}
	if digits > 0 {
		tok, err := strconv.Atoi(line[:digits])
		if err != nil {
			return miRecord{}, false
		}
		rec.Token = tok
	}
	if digits >= len(line) {
		return miRecord{}, false
	}
	rec.Kind = line[digits]
	rest := line[digits+1:]
	switch rec.Kind {
	case '^', '*', '=':
		rec.Class, _, _ = strings.Cut(rest, ",")
	case '~', '@', '&':
		rec.Text = unquoteMI(rest)
	default:
		return miRecord{}, false
	}
	return rec, true
}

// miConn multiplexes one GDB/MI stream: result records are routed to the
// command that owns their token, asynchronous records go to an unbounded
// queue. A single reader goroutine never blocks on either, so a slow consumer
// cannot stall GDB's output pipe.
type miConn struct {
	w       io.Writer
	nextTok atomic.Int64
	cmdSem  chan struct{} // 1-slot semaphore: GDB sees one command at a time

	mu      sync.Mutex
	pending map[int]chan miRecord // closed (not sent on) when the stream ends
	// abandoned holds the commands that nobody waits for any more and GDB has
	// yet to answer.
	abandoned map[int]struct{}
	queue     []miRecord
	eof       bool
	onRecord  func(miRecord) bool // optional synchronous hook run before waking waiters; true consumes the record

	sig    chan struct{} // 1-buffered wakeup for next()
	doneCh chan struct{}
}

// newMIConn starts the reader goroutine on r and sends commands to w.
func newMIConn(r io.Reader, w io.Writer) *miConn {
	c := &miConn{
		w:         w,
		cmdSem:    make(chan struct{}, 1),
		pending:   make(map[int]chan miRecord),
		abandoned: make(map[int]struct{}),
		sig:       make(chan struct{}, 1),
		doneCh:    make(chan struct{}),
	}
	go c.readLoop(r)
	return c
}

// setOnRecord registers a synchronous hook invoked on every parsed MI record
// before result waiters are woken or async records are queued. A hook that
// returns true consumes the record: it is neither routed nor queued. Call
// before starting commands.
func (c *miConn) setOnRecord(fn func(miRecord) bool) {
	c.mu.Lock()
	c.onRecord = fn
	c.mu.Unlock()
}

// readMILine reads one line into buf and returns up to miMaxLine bytes of it.
// long reports that there was more.
func readMILine(r *bufio.Reader, buf []byte) (line []byte, long bool, err error) {
	line = buf[:0]
	for {
		part, err := r.ReadSlice('\n')
		if room := miMaxLine - len(line); len(part) > room {
			part, long = part[:room], true
		}
		line = append(line, part...)
		if !errors.Is(err, bufio.ErrBufferFull) {
			return line, long, err
		}
	}
}

func (c *miConn) readLoop(r io.Reader) {
	br := bufio.NewReaderSize(r, 64<<10)
	var buf []byte
	for ended := false; !ended; {
		line, long, err := readMILine(br, buf)
		buf, ended = line, err != nil
		rec, ok := parseMILine(string(line))
		if !ok {
			continue
		}
		rec.Long = long
		c.mu.Lock()
		hook := c.onRecord
		c.mu.Unlock()
		if hook != nil && hook(rec) {
			continue
		}
		switch rec.Kind {
		case '^':
			c.mu.Lock()
			ch := c.pending[rec.Token]
			delete(c.pending, rec.Token)
			_, late := c.abandoned[rec.Token]
			delete(c.abandoned, rec.Token) // a resume can still fail after its ^running
			c.mu.Unlock()
			switch {
			case ch != nil:
				ch <- rec // 1-buffered and removed from pending: sent at most once
			case !late && rec.Class == "error":
				// Forward unmatched async exec errors (e.g. mi-async abort after ^running)
				// so the worker can log the error and re-publish the stop instead of wedging.
				c.mu.Lock()
				c.queue = append(c.queue, rec)
				c.mu.Unlock()
				c.wake()
			}
		case '=':
			if rec.Class == "breakpoint-modified" || rec.Class == "breakpoint-deleted" {
				c.mu.Lock()
				c.queue = append(c.queue, rec)
				c.mu.Unlock()
				c.wake()
			}
		default:
			c.mu.Lock()
			c.queue = append(c.queue, rec)
			c.mu.Unlock()
			c.wake()
		}
	}
	// EOF or read error: fail all waiters.
	c.mu.Lock()
	c.eof = true
	for tok, ch := range c.pending {
		close(ch)
		delete(c.pending, tok)
	}
	c.mu.Unlock()
	close(c.doneCh)
	c.wake()
}

func (c *miConn) wake() {
	select {
	case c.sig <- struct{}{}:
	default:
	}
}

// done is closed once the stream ends.
func (c *miConn) done() <-chan struct{} { return c.doneCh }

// hasPendingStop reports whether a *stopped record is already queued.
func (c *miConn) hasPendingStop() bool {
	return c.hasPending(func(rec miRecord) bool { return rec.Kind == '*' && rec.Class == "stopped" })
}

// hasPendingResult reports whether the outcome of a resume, a *stopped record or
// a late ^error, is already queued.
func (c *miConn) hasPendingResult() bool {
	return c.hasPendingStop() || c.hasPending(func(rec miRecord) bool { return rec.Kind == '^' })
}

func (c *miConn) hasPending(match func(miRecord) bool) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.ContainsFunc(c.queue, match)
}

// command sends mi (without token) and waits for its result record. It
// returns *MIError for `^error`, ErrNotActive once the stream has ended, and
// ctx.Err() if ctx finishes first; a late result for an abandoned command is
// dropped.
func (c *miConn) command(ctx context.Context, mi string) (miRecord, error) {
	if err := c.acquire(ctx); err != nil {
		return miRecord{}, err
	}
	defer c.release()
	return c.send(ctx, mi)
}

// acquire waits until no other command is in flight and keeps others from
// starting until release.
func (c *miConn) acquire(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case c.cmdSem <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-c.doneCh:
		return ErrNotActive
	}
}

func (c *miConn) release() { <-c.cmdSem }

// send is command for a caller that holds the connection through acquire.
func (c *miConn) send(ctx context.Context, mi string) (miRecord, error) {
	tok := int(c.nextTok.Add(1))
	ch := make(chan miRecord, 1)
	c.mu.Lock()
	if c.eof {
		c.mu.Unlock()
		return miRecord{}, ErrNotActive
	}
	c.pending[tok] = ch
	c.mu.Unlock()

	if _, err := fmt.Fprintf(c.w, "%d%s\n", tok, mi); err != nil {
		c.forget(tok)
		return miRecord{}, fmt.Errorf("%w: %w", ErrNotActive, err)
	}

	select {
	case rec, ok := <-ch:
		if !ok {
			return miRecord{}, ErrNotActive
		}
		if rec.Long {
			return miRecord{}, errMILineTooLong
		}
		if rec.Class == "error" {
			return rec, &MIError{Msg: extractField(rec.Line, "msg")}
		}
		return rec, nil
	case <-ctx.Done():
		c.forget(tok)
		return miRecord{}, ctx.Err()
	}
}

func (c *miConn) forget(tok int) {
	c.mu.Lock()
	if _, unanswered := c.pending[tok]; unanswered {
		delete(c.pending, tok)
		c.abandoned[tok] = struct{}{}
	}
	c.mu.Unlock()
}

// next blocks for the next asynchronous record ('*', '~', '@', '&'). It
// returns false after the stream ends and the queue has drained. It is meant
// for a single consumer goroutine.
func (c *miConn) next() (miRecord, bool) {
	for {
		c.mu.Lock()
		if len(c.queue) > 0 {
			rec := c.queue[0]
			c.queue[0] = miRecord{}
			c.queue = c.queue[1:]
			c.mu.Unlock()
			return rec, true
		}
		eof := c.eof
		c.mu.Unlock()
		if eof {
			return miRecord{}, false
		}
		<-c.sig
	}
}
