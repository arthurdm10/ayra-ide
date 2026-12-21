//go:build !linux

package debug

// ProcMap describes one virtual memory mapping entry.
type ProcMap struct {
	Start uint64
	End   uint64
	Perms string
	Path  string
}

func parseProcMaps(string) []ProcMap { return nil }

func readProcMaps(int) ([]ProcMap, error) { return nil, nil }
