package debug

import (
	"fmt"
	"net"
	"os"
)

// socketAddr returns an address of the socket name in dir that is valid until
// done is called. The path of dir itself can be too long for one.
func socketAddr(dir, name string) (addr *net.UnixAddr, done func(), err error) {
	d, err := os.Open(dir)
	if err != nil {
		return nil, nil, err
	}
	path := fmt.Sprintf("/proc/self/fd/%d/%s", d.Fd(), name)
	return &net.UnixAddr{Name: path, Net: "unix"}, func() { _ = d.Close() }, nil
}
