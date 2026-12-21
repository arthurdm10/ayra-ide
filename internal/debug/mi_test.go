package debug

import (
	"bufio"
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"
)

// miServer is the fake GDB end of a miConn pipe pair.
type miServer struct {
	cmds *bufio.Reader // commands the conn wrote
	out  *io.PipeWriter
	in   *io.PipeReader
}

func newTestMIConn(t *testing.T) (*miConn, *miServer) {
	t.Helper()
	outR, outW := io.Pipe() // gdb stdout -> conn
	inR, inW := io.Pipe()   // conn -> gdb stdin
	t.Cleanup(func() { _ = outW.Close(); _ = inR.Close(); _ = inW.Close() })
	return newMIConn(outR, inW), &miServer{cmds: bufio.NewReader(inR), out: outW, in: inR}
}

func (s *miServer) readCmd(t *testing.T) string {
	t.Helper()
	line, err := s.cmds.ReadString('\n')
	if err != nil && !errors.Is(err, io.ErrClosedPipe) {
		t.Errorf("server read command: %v", err)
	}
	return strings.TrimSuffix(line, "\n")
}

func (s *miServer) send(t *testing.T, lines ...string) {
	t.Helper()
	for _, l := range lines {
		// A failed write only means the test is over; the assertions on the
		// conn side report real breakage.
		if _, err := io.WriteString(s.out, l+"\n"); err != nil {
			return
		}
	}
}

func TestParseMILine(t *testing.T) {
	tests := []struct {
		line string
		want miRecord
		ok   bool
	}{
		{"5^running", miRecord{Token: 5, Kind: '^', Class: "running", Line: "5^running"}, true},
		{`*stopped,frame={addr="0x1"}`, miRecord{Kind: '*', Class: "stopped", Line: `*stopped,frame={addr="0x1"}`}, true},
		{`~"Starting program\n"`, miRecord{Kind: '~', Text: "Starting program\n", Line: `~"Starting program\n"`}, true},
		{`&"warning: x\n"`, miRecord{Kind: '&', Text: "warning: x\n", Line: `&"warning: x\n"`}, true},
		{`@"target out"`, miRecord{Kind: '@', Text: "target out", Line: `@"target out"`}, true},
		{`=thread-group-added,id="i1"`, miRecord{Kind: '=', Class: "thread-group-added", Line: `=thread-group-added,id="i1"`}, true},
		{"12^done\r", miRecord{Token: 12, Kind: '^', Class: "done", Line: "12^done"}, true},
		{"(gdb) ", miRecord{}, false},
		{"(gdb)", miRecord{}, false},
		{"", miRecord{}, false},
		{"   ", miRecord{}, false},
		{"123", miRecord{}, false},
		{"garbage", miRecord{}, false},
	}
	for _, tt := range tests {
		got, ok := parseMILine(tt.line)
		if ok != tt.ok || got != tt.want {
			t.Errorf("parseMILine(%q) = %+v, %v; want %+v, %v", tt.line, got, ok, tt.want, tt.ok)
		}
	}
}

func TestMIConnRoutesResultByToken(t *testing.T) {
	c, srv := newTestMIConn(t)
	go func() {
		cmd := srv.readCmd(t)
		if cmd != "1-exec-continue" {
			t.Errorf("command line = %q", cmd)
		}
		srv.send(t, `*running,thread-id="all"`, `=thread-group-added,id="i1"`, "1^running", "(gdb)")
	}()
	rec, err := c.command(t.Context(), "-exec-continue")
	if err != nil {
		t.Fatalf("command: %v", err)
	}
	if rec.Class != "running" || rec.Token != 1 {
		t.Fatalf("rec = %+v", rec)
	}
	async, ok := c.next()
	if !ok || async.Kind != '*' || async.Class != "running" {
		t.Fatalf("next() = %+v, %v", async, ok)
	}
}

func TestMIConnErrorResult(t *testing.T) {
	c, srv := newTestMIConn(t)
	go func() {
		srv.readCmd(t)
		srv.send(t, `1^error,msg="No symbol \"x\""`)
	}()
	_, err := c.command(t.Context(), "-data-evaluate-expression x")
	me, ok := errors.AsType[*MIError](err)
	if !ok {
		t.Fatalf("err = %v, want *MIError", err)
	}
	if me.Msg != `No symbol "x"` || me.Error() != me.Msg {
		t.Fatalf("Msg = %q", me.Msg)
	}
}

func TestMIConnEOF(t *testing.T) {
	c, srv := newTestMIConn(t)
	go func() {
		srv.readCmd(t)
		_ = srv.out.Close()
	}()
	_, err := c.command(t.Context(), "-exec-continue")
	if !errors.Is(err, ErrNotActive) {
		t.Fatalf("err = %v, want ErrNotActive", err)
	}
	select {
	case <-c.done():
	case <-time.After(2 * time.Second):
		t.Fatal("done() not closed")
	}
	if rec, ok := c.next(); ok {
		t.Fatalf("next() = %+v, want false", rec)
	}
}

func TestMIConnCommandAfterEOF(t *testing.T) {
	c, srv := newTestMIConn(t)
	_ = srv.out.Close()
	<-c.done()
	_, err := c.command(t.Context(), "-exec-continue")
	if !errors.Is(err, ErrNotActive) {
		t.Fatalf("err = %v, want ErrNotActive", err)
	}
}

func TestMIConnWriteFailure(t *testing.T) {
	c, srv := newTestMIConn(t)
	_ = srv.in.Close() // gdb stdin gone: writes fail
	_, err := c.command(t.Context(), "-exec-continue")
	if !errors.Is(err, ErrNotActive) {
		t.Fatalf("err = %v, want ErrNotActive", err)
	}
}

func TestMIConnNextDrainsQueueAfterEOF(t *testing.T) {
	c, srv := newTestMIConn(t)
	srv.send(t, `~"a"`, `~"b"`)
	_ = srv.out.Close()
	<-c.done()
	for _, want := range []string{"a", "b"} {
		rec, ok := c.next()
		if !ok || rec.Text != want {
			t.Fatalf("next() = %+v, %v; want %q", rec, ok, want)
		}
	}
	if _, ok := c.next(); ok {
		t.Fatal("next() = true after drain")
	}
}

func TestMIConnContextTimeout(t *testing.T) {
	c, srv := newTestMIConn(t)
	go srv.readCmd(t)
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	_, err := c.command(ctx, "-exec-continue")
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want DeadlineExceeded", err)
	}
}

func TestMIConnLateResultDropped(t *testing.T) {
	c, srv := newTestMIConn(t)
	abandoned := make(chan struct{})
	go func() {
		srv.readCmd(t)
		<-abandoned
		srv.send(t, "1^done") // late answer to the abandoned command
		if cmd := srv.readCmd(t); cmd != "2-second" {
			t.Errorf("second command line = %q", cmd)
		}
		srv.send(t, "2^running")
	}()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	_, err := c.command(ctx, "-first")
	close(abandoned)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("first err = %v", err)
	}
	rec, err := c.command(t.Context(), "-second")
	if err != nil || rec.Class != "running" {
		t.Fatalf("second = %+v, %v", rec, err)
	}
}

func TestMIConnSerializesCommands(t *testing.T) {
	c, srv := newTestMIConn(t)
	lines := make(chan string, 2)
	go func() {
		for range 2 {
			lines <- srv.readCmd(t)
		}
	}()
	errs := make(chan error, 2)
	for _, mi := range []string{"-a", "-b"} {
		go func() { _, err := c.command(t.Context(), mi); errs <- err }()
	}
	first := <-lines
	select {
	case extra := <-lines:
		t.Fatalf("second command %q written before first result", extra)
	case <-time.After(50 * time.Millisecond):
	}
	srv.send(t, first[:1]+"^done")
	second := <-lines
	srv.send(t, second[:1]+"^done")
	for range 2 {
		if err := <-errs; err != nil {
			t.Fatalf("command: %v", err)
		}
	}
}

func TestMIConnAsyncNeverBlocksReader(t *testing.T) {
	c, srv := newTestMIConn(t)
	go func() {
		srv.readCmd(t)
		for range 10000 {
			srv.send(t, `~"x"`)
		}
		srv.send(t, "1^done")
	}()
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	if _, err := c.command(ctx, "-gdb-version"); err != nil {
		t.Fatalf("command: %v", err)
	}
	for i := range 10000 {
		if rec, ok := c.next(); !ok || rec.Text != "x" {
			t.Fatalf("next #%d = %+v, %v", i, rec, ok)
		}
	}
}

func TestMIConnOversizedLineEndsReader(t *testing.T) {
	c, srv := newTestMIConn(t)
	go func() {
		srv.send(t, `~"`+strings.Repeat("x", 2<<20)+`"`) // fails once the pipe closes; ignored
	}()
	select {
	case <-c.done():
	case <-time.After(2 * time.Second):
		t.Fatal("done() not closed after oversized line")
	}
	if _, err := c.command(t.Context(), "-x"); !errors.Is(err, ErrNotActive) {
		t.Fatalf("err = %v", err)
	}
}
