//go:build !linux

package debug

import (
	"net"
	"path/filepath"
)

// socketAddr returns the address of the socket name in dir.
func socketAddr(dir, name string) (addr *net.UnixAddr, done func(), err error) {
	return &net.UnixAddr{Name: filepath.Join(dir, name), Net: "unix"}, func() {}, nil
}
