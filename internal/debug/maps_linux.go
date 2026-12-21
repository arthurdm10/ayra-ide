//go:build linux

package debug

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

// ProcMap describes one virtual memory mapping entry from /proc/<pid>/maps.
type ProcMap struct {
	Start uint64
	End   uint64
	Perms string
	Path  string
}

// parseProcMaps parses the text of /proc/<pid>/maps into ProcMap entries.
func parseProcMaps(content string) []ProcMap {
	var out []ProcMap
	for line := range strings.SplitSeq(content, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 5 {
			continue
		}
		startStr, endStr, ok := strings.Cut(fields[0], "-")
		if !ok {
			continue
		}
		start, err1 := strconv.ParseUint(startStr, 16, 64)
		end, err2 := strconv.ParseUint(endStr, 16, 64)
		if err1 != nil || err2 != nil {
			continue
		}
		path := ""
		if len(fields) >= 6 {
			path = strings.Join(fields[5:], " ")
		}
		out = append(out, ProcMap{
			Start: start,
			End:   end,
			Perms: fields[1],
			Path:  path,
		})
	}
	return out
}

func readProcMaps(pid int) ([]ProcMap, error) {
	if pid <= 0 {
		return nil, nil
	}
	raw, err := os.ReadFile(fmt.Sprintf("/proc/%d/maps", pid))
	if err != nil {
		return nil, err
	}
	return parseProcMaps(string(raw)), nil
}
