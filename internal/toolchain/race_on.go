//go:build race

package toolchain

// raceSlowdown stretches the limit on a disassembly for tests under the race
// detector, which makes parsing a listing several times slower.
const raceSlowdown = 6
