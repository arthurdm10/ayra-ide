package lang_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/arthurdm10/ayra-ide/internal/lang"
)

func TestDescribeSyscall(t *testing.T) {
	t.Parallel()

	const neg100, neg1 = 0xffff_ffff_ffff_ff9c, 0xffff_ffff_ffff_ffff
	hello := []byte("Hello\n\x00\x01\"\xff and more")
	path := []byte("/etc/passwd\x00junk")
	type mem = [6][]byte
	for name, tc := range map[string]struct {
		num  int
		args [6]uint64
		mem  mem
		want string
	}{
		"write":          {1, [6]uint64{1, 0x402000, 6}, mem{1: hello}, `rdi fd=1 (stdout) | rsi buf=0x402000 "Hello\n" | rdx count=6`},
		"escaped":        {1, [6]uint64{2, 0x402000, 10}, mem{1: hello}, `rdi fd=2 (stderr) | rsi buf=0x402000 "Hello\n\x00\x01\"\xff" | rdx count=10`},
		"longer buffer":  {1, [6]uint64{5, 0x402000, 6000}, mem{1: hello[:5]}, `rdi fd=5 | rsi buf=0x402000 "Hello"… | rdx count=6000`},
		"empty buffer":   {1, [6]uint64{1, 0x402000, 0}, mem{1: hello}, `rdi fd=1 (stdout) | rsi buf=0x402000 "" | rdx count=0`},
		"huge count":     {1, [6]uint64{1, 0x402000, neg1}, mem{1: hello[:5]}, `rdi fd=1 (stdout) | rsi buf=0x402000 "Hello"… | rdx count=18446744073709551615 (0xffffffffffffffff)`},
		"bad buffer":     {1, [6]uint64{1, 0x10, 6}, mem{}, `rdi fd=1 (stdout) | rsi buf=0x10 | rdx count=6`},
		"read":           {0, [6]uint64{0, 0x402000, 6}, mem{1: hello}, `rdi fd=0 (stdin) | rsi buf=0x402000 | rdx count=6`},
		"open":           {2, [6]uint64{0x402000, 0x241, 0o644}, mem{0: path}, `rdi pathname=0x402000 "/etc/passwd" | rsi flags=O_WRONLY|O_CREAT|O_TRUNC | rdx mode=0644`},
		"endless path":   {80, [6]uint64{0x402000}, mem{0: path[:4]}, `rdi path=0x402000 "/etc"…`},
		"openat":         {257, [6]uint64{neg100, 0x402000}, mem{1: path}, `rdi dirfd=-100 (AT_FDCWD) | rsi pathname=0x402000 "/etc/passwd" | rdx flags=O_RDONLY | r10 mode=0`},
		"openat 32 bits": {257, [6]uint64{0xffff_ff9c, 0x402000, 3 | 1<<13 | 1<<40}, mem{}, `rdi dirfd=-100 (AT_FDCWD) | rsi pathname=0x402000 | rdx flags=0x10000002003 | r10 mode=0`},
		"dirfd":          {262, [6]uint64{1, 0x402000, 0x403000, 0x1100}, mem{1: {0}}, `rdi dirfd=1 (stdout) | rsi pathname=0x402000 "" | rdx statbuf=0x403000 | r10 flags=AT_SYMLINK_NOFOLLOW|AT_EMPTY_PATH`},
		"shared bits":    {2, [6]uint64{0, 0x101000 | 0x410000}, mem{}, `rdi pathname=0x0 | rsi flags=O_RDONLY|O_SYNC|O_TMPFILE | rdx mode=0`},
		"part of them":   {2, [6]uint64{0, 0x1000 | 0x10000, neg1}, mem{}, `rdi pathname=0x0 | rsi flags=O_RDONLY|O_DSYNC|O_DIRECTORY | rdx mode=0xffffffffffffffff`},
		"mmap":           {9, [6]uint64{0, 4096, 3, 0x22, neg1, 0}, mem{}, `rdi addr=0x0 | rsi length=4096 | rdx prot=PROT_READ|PROT_WRITE | r10 flags=MAP_PRIVATE|MAP_ANONYMOUS | r8 fd=-1 | r9 offset=0`},
		"no protection":  {10, [6]uint64{0x1000, 4096, 0}, mem{}, `rdi addr=0x1000 | rsi len=4096 | rdx prot=PROT_NONE`},
		"no map type":    {9, [6]uint64{0, 1, 8, 0x20}, mem{}, `rdi addr=0x0 | rsi length=1 | rdx prot=0x8 | r10 flags=MAP_ANONYMOUS | r8 fd=0 (stdin) | r9 offset=0`},
		"lseek":          {8, [6]uint64{3, neg1, 2}, mem{}, `rdi fd=3 | rsi offset=-1 | rdx whence=SEEK_END`},
		"wide fd":        {3, [6]uint64{0x5_0000_0001}, mem{}, `rdi fd=1 (stdout) (0x500000001)`},
		"exit":           {60, [6]uint64{0xffff_ffff}, mem{}, `rdi status=-1`},
		"socket":         {41, [6]uint64{2, 0x80801}, mem{}, `rdi domain=AF_INET | rsi type=SOCK_STREAM|SOCK_NONBLOCK|SOCK_CLOEXEC | rdx protocol=0`},
		"no kinds":       {13, [6]uint64{2, 0x402000, 0, 8}, mem{1: hello}, `rdi sig=0x2 | rsi act=0x402000 | rdx oact=0x0 | r10 sigsetsize=0x8`},
		"no arguments":   {39, [6]uint64{7}, mem{}, ``},
		"unknown call":   {999, [6]uint64{1, 2, 3, 4, 5, 0xff}, mem{1: hello}, `rdi=0x1 | rsi=0x2 | rdx=0x3 | r10=0x4 | r8=0x5 | r9=0xff`},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, strings.Join(lang.DescribeSyscall(tc.num, tc.args, tc.mem), " | "))
		})
	}
}
