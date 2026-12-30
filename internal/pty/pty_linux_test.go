package pty

import (
	"io"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func openPair(t *testing.T) (master, slave io.ReadWriteCloser, name string) {
	t.Helper()
	m, s, err := Open()
	require.NoError(t, err, "Open")
	t.Cleanup(func() {
		_ = s.Close()
		_ = m.Close()
	})
	return m, s, s.Name()
}

func TestOpenRoundTrip(t *testing.T) {
	m, s, name := openPair(t)
	require.True(t, strings.HasPrefix(name, "/dev/pts/"), "slave name = %q, want /dev/pts/N", name)
	_, err := s.Write([]byte("hi\n"))
	require.NoError(t, err, "slave write")

	got := make(chan string, 1)
	go func() {
		var out []byte
		buf := make([]byte, 64)
		for len(out) < len("hi\r\n") {
			n, err := m.Read(buf)
			out = append(out, buf[:n]...)
			if err != nil {
				break
			}
		}
		got <- string(out)
	}()
	select {
	case out := <-got:
		require.Equal(t, "hi\r\n", out, "master read")
	case <-time.After(2 * time.Second):
		require.FailNow(t, "master read timed out")
	}
}

func TestCloseUnblocksRead(t *testing.T) {
	m, _, _ := openPair(t)
	done := make(chan error, 1)
	go func() {
		_, err := m.Read(make([]byte, 16))
		done <- err
	}()
	time.Sleep(50 * time.Millisecond) // let the read block
	_ = m.Close()
	select {
	case err := <-done:
		require.Error(t, err, "read after Close returned no error")
	case <-time.After(time.Second):
		require.FailNow(t, "master.Close did not unblock a pending Read within 1s")
	}
}

// The text after the first line keeps the kernel busy echoing once the program
// has its input, which makes the race that FlushEcho closes easy to hit.
func TestFlushEchoBeforeClose(t *testing.T) {
	typed := "x\n" + strings.Repeat("y", 2000)
	for range 200 {
		m, s, err := Open()
		require.NoError(t, err, "Open")
		echoed := make(chan string, 1)
		go func() {
			out, _ := io.ReadAll(m) // ends with EIO once the slave is closed
			echoed <- string(out)
		}()
		go func() { _, _ = m.WriteString(typed) }()

		_, err = s.Read(make([]byte, 16))
		require.NoError(t, err, "slave read")
		FlushEcho(s)
		require.NoError(t, s.Close(), "slave close")

		out := <-echoed
		_ = m.Close()
		require.Len(t, out, len("x\r\n")+2000, "echo read from the master")
	}
}
