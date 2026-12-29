//go:build ignore

// Command cores prints how many CPUs Go would use here. Unlike nproc, that
// respects the CPU quota of a container.
package main

import (
	"fmt"
	"runtime"
)

func main() { fmt.Println(runtime.GOMAXPROCS(0)) }
