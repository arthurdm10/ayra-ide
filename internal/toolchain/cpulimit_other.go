//go:build !linux

package toolchain

import (
	"os"
	"time"
)

// limitCPU does nothing here: RunConsole, its only user, needs Linux too.
func limitCPU(int, time.Duration) {}

func waitCPUTime(int) time.Duration { return 0 }

func hitCPULimit(*os.ProcessState, time.Duration, time.Duration) bool { return false }
