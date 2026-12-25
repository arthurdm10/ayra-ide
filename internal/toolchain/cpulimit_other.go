//go:build !linux

package toolchain

import (
	"os"
	"time"
)

// limitCPU does nothing here: RunConsole, its only user, needs Linux too.
func limitCPU(int, time.Duration) {}

func hitCPULimit(*os.ProcessState, time.Duration) bool { return false }
