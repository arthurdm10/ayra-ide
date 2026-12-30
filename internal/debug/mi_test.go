package debug

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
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
	assert.False(t, err != nil && !errors.Is(err, io.ErrClosedPipe), "server read command: %v", err)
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
		assert.Equal(t, tt.ok, ok, "parseMILine(%q)", tt.line)
		assert.Equal(t, tt.want, got, "parseMILine(%q)", tt.line)
	}
}

func TestMIConnRoutesResultByToken(t *testing.T) {
	c, srv := newTestMIConn(t)
	go func() {
		cmd := srv.readCmd(t)
		assert.Equal(t, "1-exec-continue", cmd, "command line")
		srv.send(t, `*running,thread-id="all"`, `=thread-group-added,id="i1"`, "1^running", "(gdb)")
	}()
	rec, err := c.command(t.Context(), "-exec-continue")
	require.NoError(t, err, "command")
	require.Equal(t, "running", rec.Class)
	require.Equal(t, 1, rec.Token)
	async, ok := c.next()
	require.True(t, ok, "next() = %+v, %v", async, ok)
	require.Equal(t, byte('*'), async.Kind, "next() = %+v, %v", async, ok)
	require.Equal(t, "running", async.Class, "next() = %+v, %v", async, ok)
}

func TestMIConnErrorResult(t *testing.T) {
	c, srv := newTestMIConn(t)
	go func() {
		srv.readCmd(t)
		srv.send(t, `1^error,msg="No symbol \"x\""`)
	}()
	_, err := c.command(t.Context(), "-data-evaluate-expression x")
	me, ok := errors.AsType[*MIError](err)
	require.True(t, ok, "err = %v, want *MIError", err)
	require.Equal(t, `No symbol "x"`, me.Msg)
	require.Equal(t, me.Msg, me.Error())
}

func TestMIConnEOF(t *testing.T) {
	c, srv := newTestMIConn(t)
	go func() {
		srv.readCmd(t)
		_ = srv.out.Close()
	}()
	_, err := c.command(t.Context(), "-exec-continue")
	require.ErrorIs(t, err, ErrNotActive, "err = %v, want ErrNotActive", err)
	select {
	case <-c.done():
	case <-time.After(2 * time.Second):
		require.FailNow(t, "done() not closed")
	}
	rec, ok := c.next()
	require.False(t, ok, "next() = %+v, want false", rec)
}

func TestMIConnCommandAfterEOF(t *testing.T) {
	c, srv := newTestMIConn(t)
	_ = srv.out.Close()
	<-c.done()
	_, err := c.command(t.Context(), "-exec-continue")
	require.ErrorIs(t, err, ErrNotActive, "err = %v, want ErrNotActive", err)
}

func TestMIConnWriteFailure(t *testing.T) {
	c, srv := newTestMIConn(t)
	_ = srv.in.Close() // gdb stdin gone: writes fail
	_, err := c.command(t.Context(), "-exec-continue")
	require.ErrorIs(t, err, ErrNotActive, "err = %v, want ErrNotActive", err)
}

func TestMIConnNextDrainsQueueAfterEOF(t *testing.T) {
	c, srv := newTestMIConn(t)
	srv.send(t, `~"a"`, `~"b"`)
	_ = srv.out.Close()
	<-c.done()
	for _, want := range []string{"a", "b"} {
		rec, ok := c.next()
		require.True(t, ok, "next() = %+v, %v; want %q", rec, ok, want)
		require.Equal(t, want, rec.Text, "next() = %+v, %v; want %q", rec, ok, want)
	}
	_, ok := c.next()
	require.False(t, ok, "next() = true after drain")
}

func TestMIConnContextTimeout(t *testing.T) {
	c, srv := newTestMIConn(t)
	go srv.readCmd(t)
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	_, err := c.command(ctx, "-exec-continue")
	require.ErrorIs(t, err, context.DeadlineExceeded, "err = %v, want DeadlineExceeded", err)
}

func TestMIConnLateResultDropped(t *testing.T) {
	c, srv := newTestMIConn(t)
	abandoned := make(chan struct{})
	go func() {
		srv.readCmd(t)
		<-abandoned
		srv.send(t, "1^done") // late answer to the abandoned command
		assert.Equal(t, "2-second", srv.readCmd(t), "second command line")
		srv.send(t, "2^running")
	}()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	_, err := c.command(ctx, "-first")
	close(abandoned)
	require.ErrorIs(t, err, context.DeadlineExceeded, "first err")
	rec, err := c.command(t.Context(), "-second")
	require.NoError(t, err)
	require.Equal(t, "running", rec.Class)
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
		require.FailNow(t, fmt.Sprintf("second command %q written before first result", extra))
	case <-time.After(50 * time.Millisecond):
	}
	srv.send(t, first[:1]+"^done")
	second := <-lines
	srv.send(t, second[:1]+"^done")
	for range 2 {
		require.NoError(t, <-errs, "command")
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
	_, err := c.command(ctx, "-gdb-version")
	require.NoError(t, err, "command")
	for i := range 10000 {
		rec, ok := c.next()
		require.True(t, ok, "next #%d = %+v, %v", i, rec, ok)
		require.Equal(t, "x", rec.Text, "next #%d = %+v, %v", i, rec, ok)
	}
}

// A line over the limit costs the command that asked for it, not the session.
func TestMIConnOversizedLineFailsItsCommand(t *testing.T) {
	c, srv := newTestMIConn(t)
	long := strings.Repeat("x", miMaxLine)
	go func() {
		srv.readCmd(t)
		srv.send(t, `~"`+long+`"`, `1^done,asm_insns=["`+long+`"]`)
		srv.readCmd(t)
		srv.send(t, "2^done")
	}()
	_, err := c.command(t.Context(), "-first")
	require.ErrorIs(t, err, errMILineTooLong)
	_, isMI := errors.AsType[*MIError](err)
	require.False(t, isMI, "GDB did not refuse the command")
	_, err = c.command(t.Context(), "-second")
	require.NoError(t, err)
	rec, ok := c.next()
	require.True(t, ok)
	assert.Equal(t, byte('~'), rec.Kind)
	assert.NotEmpty(t, rec.Text)
}

func TestMIConnLateErrorDropped(t *testing.T) {
	c, srv := newTestMIConn(t)
	go func() {
		srv.readCmd(t)
		srv.readCmd(t)
	}()
	for _, mi := range []string{"-query", "-exec"} {
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
		_, err := c.command(ctx, mi)
		cancel()
		require.ErrorIs(t, err, context.DeadlineExceeded)
	}
	srv.send(t, `1^error,msg="late"`, "2^running", `2^error,msg="cannot resume"`)
	rec, ok := c.next()
	require.True(t, ok)
	assert.Equal(t, `2^error,msg="cannot resume"`, rec.Line, "only a resume can fail after its answer")
}

func TestDecodeMI(t *testing.T) {
	for in, want := range map[string]string{
		`plain`:                    "plain",
		`\303\211\346\227\245`:     "É日",
		"\xc3\x89":                 "É",
		`\a\b\e\f\n\r\t\v\0\33[1m`: "\a\b\x1b\f\n\r\t\v\x00\x1b[1m",
		`a\\b \"q\"`:               `a\b "q"`,
		`\\303`:                    `\303`,
		`\1234`:                    "S4",
	} {
		assert.Equal(t, want, unquoteMI(`"`+in+`"`), in)
	}
	assert.Equal(t, "/tmp/É", extractField(`*stopped,fullname="/tmp/\303\211",line="3"`, "fullname"))
}
