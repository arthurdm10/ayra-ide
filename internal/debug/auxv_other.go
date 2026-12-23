//go:build !linux

package debug

import "errors"

func readAuxvEntry(int) (uint64, error) {
	return 0, errors.New("auxiliary vector not supported on this platform")
}

func parseAuxvEntry([]byte) (uint64, bool) { return 0, false }
