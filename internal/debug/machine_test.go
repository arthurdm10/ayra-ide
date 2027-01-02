package debug

import (
	"bufio"
	"io"
	"net"
	"regexp"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// An answer of QEMU's that comes too late must not hide a later power-off.
func TestMachineOffAfterATimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ours, qemu := net.Pipe()
		defer func() { _, _ = ours.Close(), qemu.Close() }()
		s := &gdbSession{}
		s.useQMP(ours)
		go func() {
			id := regexp.MustCompile(`"id":\d+`)
			requests := bufio.NewScanner(qemu)
			var late string
			for n := 0; requests.Scan(); n++ {
				answer := `{"return":{},` + id.FindString(requests.Text()) + "}\n"
				switch n {
				case 0: // half an answer in time
					_, _ = io.WriteString(qemu, answer[:9])
					late = answer[9:]
				case 1:
					_, _ = io.WriteString(qemu, late+answer)
				default:
					_, _ = io.WriteString(qemu, `{"event":"SHUTDOWN"}`+"\n"+answer)
				}
			}
		}()
		start := time.Now()
		assert.False(t, s.machineOff())
		require.Equal(t, commandTimeout, time.Since(start), "the first answer is late")
		assert.False(t, s.machineOff())
		assert.Equal(t, commandTimeout, time.Since(start), "the second is not")
		assert.True(t, s.machineOff())
	})
}
