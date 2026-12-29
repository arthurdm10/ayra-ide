package debug

// exitCatches covers exit and exit_group made with the 64-bit syscall
// instruction (0f 05) and with int 0x80 (cd 80), whose 32-bit numbers mean
// write and ioprio_get in the 64-bit table. At the stop RIP is just past the
// two-byte instruction.
var exitCatches = []exitCatch{
	{"60", "231", "*(unsigned short*)($rip-2) == 0x050f"},
	{"1", "252", "*(unsigned short*)($rip-2) == 0x80cd"},
}
