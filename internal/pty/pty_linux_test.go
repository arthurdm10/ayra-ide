package pty

import (
	"io"
	"strings"
	"testing"
	"time"
)

func openPair(t *testing.T) (master, slave io.ReadWriteCloser, name string) {
	t.Helper()
	m, s, err := Open()
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() {
		_ = s.Close()
		_ = m.Close()
	})
	return m, s, s.Name()
}

func TestOpenRoundTrip(t *testing.T) {
	m, s, name := openPair(t)
	if !strings.HasPrefix(name, "/dev/pts/") {
		t.Fatalf("slave name = %q, want /dev/pts/N", name)
	}
	if _, err := s.Write([]byte("hi\n")); err != nil {
		t.Fatalf("slave write: %v", err)
	}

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
		if out != "hi\r\n" {
			t.Fatalf("master read %q, want %q", out, "hi\r\n")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("master read timed out")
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
		if err == nil {
			t.Fatal("read after Close returned no error")
		}
	case <-time.After(time.Second):
		t.Fatal("master.Close did not unblock a pending Read within 1s")
	}
}
