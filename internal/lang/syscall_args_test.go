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
		"no kinds":       {7, [6]uint64{0x402000, 2, neg1}, mem{0: hello}, `rdi fds=0x402000 | rsi nfds=0x2 | rdx timeout=0xffffffffffffffff`},
		"rt_sigaction":   {13, [6]uint64{2, 0x402000, 0, 8}, mem{1: hello}, `rdi sig=SIGINT | rsi act=0x402000 | rdx oact=0x0 | r10 sigsetsize=0x8`},
		"kill":           {62, [6]uint64{42, 9}, mem{}, `rdi pid=42 | rsi sig=SIGKILL`},
		"signal 0":       {62, [6]uint64{42, 0}, mem{}, `rdi pid=42 | rsi sig=0x0`},
		"real-time":      {62, [6]uint64{42, 34}, mem{}, `rdi pid=42 | rsi sig=0x22`},
		"not a signal":   {62, [6]uint64{42, 0x109}, mem{}, `rdi pid=42 | rsi sig=0x109`},
		"tgkill":         {234, [6]uint64{42, 43, 31}, mem{}, `rdi tgid=42 | rsi tid=43 | rdx sig=SIGSYS`},
		"fork by clone":  {56, [6]uint64{0x1200011}, mem{}, `rdi flags=CLONE_CHILD_CLEARTID|CLONE_CHILD_SETTID|SIGCHLD | rsi stack=0x0 | rdx ptid=0x0 | r10 ctid=0x0 | r8 tls=0x0`},
		"thread":         {56, [6]uint64{0x3d0f00, 0x7000, 0x1, 0x2, 0x3}, mem{}, `rdi flags=CLONE_VM|CLONE_FS|CLONE_FILES|CLONE_SIGHAND|CLONE_THREAD|CLONE_SYSVSEM|CLONE_SETTLS|CLONE_PARENT_SETTID|CLONE_CHILD_CLEARTID | rsi stack=0x7000 | rdx ptid=0x1 | r10 ctid=0x2 | r8 tls=0x3`},
		"clone unnamed":  {56, [6]uint64{1<<32 | 0x100 | 34}, mem{}, `rdi flags=CLONE_VM|0x100000022 | rsi stack=0x0 | rdx ptid=0x0 | r10 ctid=0x0 | r8 tls=0x0`},
		"futex wait":     {202, [6]uint64{0x402000, 0, 1}, mem{}, `rdi uaddr=0x402000 | rsi op=FUTEX_WAIT | rdx val=0x1 | r10 timeout=0x0 | r8 uaddr2=0x0 | r9 val3=0x0`},
		"private wake":   {202, [6]uint64{0x402000, 0x81, 1}, mem{}, `rdi uaddr=0x402000 | rsi op=FUTEX_WAKE|FUTEX_PRIVATE_FLAG | rdx val=0x1 | r10 timeout=0x0 | r8 uaddr2=0x0 | r9 val3=0x0`},
		"realtime futex": {202, [6]uint64{0x402000, 0x189}, mem{}, `rdi uaddr=0x402000 | rsi op=FUTEX_WAIT_BITSET|FUTEX_PRIVATE_FLAG|FUTEX_CLOCK_REALTIME | rdx val=0x0 | r10 timeout=0x0 | r8 uaddr2=0x0 | r9 val3=0x0`},
		"unknown futex":  {202, [6]uint64{0x402000, 0x94}, mem{}, `rdi uaddr=0x402000 | rsi op=FUTEX_PRIVATE_FLAG|0x14 | rdx val=0x0 | r10 timeout=0x0 | r8 uaddr2=0x0 | r9 val3=0x0`},
		"fcntl":          {72, [6]uint64{3, 0, 10}, mem{}, `rdi fd=3 | rsi cmd=F_DUPFD | rdx arg=0xa`},
		"linux fcntl":    {72, [6]uint64{3, 1030, 10}, mem{}, `rdi fd=3 | rsi cmd=F_DUPFD_CLOEXEC | rdx arg=0xa`},
		"unknown fcntl":  {72, [6]uint64{3, 99, 0x800}, mem{}, `rdi fd=3 | rsi cmd=0x63 | rdx arg=0x800`},
		"pipe2":          {293, [6]uint64{0x402000}, mem{}, `rdi pipefd=0x402000 | rsi flags=0x0`},
		"pipe2 flags":    {293, [6]uint64{0x402000, 0x84880}, mem{}, `rdi pipefd=0x402000 | rsi flags=O_NOTIFICATION_PIPE|O_NONBLOCK|O_DIRECT|O_CLOEXEC`},
		"pipe2 unknown":  {293, [6]uint64{0x402000, 0x80001}, mem{}, `rdi pipefd=0x402000 | rsi flags=O_CLOEXEC|0x1`},
		"sendto":         {44, [6]uint64{3, 0x402000, 6, 0x4000}, mem{1: hello}, `rdi fd=3 | rsi buf=0x402000 "Hello\n" | rdx len=6 | r10 flags=MSG_NOSIGNAL | r8 dest=0x0 | r9 addrlen=0`},
		"recvfrom":       {45, [6]uint64{3, 0x402000, 6, 0x10042}, mem{}, `rdi fd=3 | rsi buf=0x402000 | rdx len=6 | r10 flags=MSG_PEEK|MSG_DONTWAIT|MSG_WAITFORONE | r8 src=0x0 | r9 addrlen=0x0`},
		"no msg flags":   {45, [6]uint64{3, 0, 0, 0}, mem{}, `rdi fd=3 | rsi buf=0x0 | rdx len=0 | r10 flags=0x0 | r8 src=0x0 | r9 addrlen=0x0`},
		"unknown msg":    {45, [6]uint64{3, 0, 0, 0x20000 | 1}, mem{}, `rdi fd=3 | rsi buf=0x0 | rdx len=0 | r10 flags=MSG_OOB|0x20000 | r8 src=0x0 | r9 addrlen=0x0`},
		"no arguments":   {39, [6]uint64{7}, mem{}, ``},
		"unknown call":   {999, [6]uint64{1, 2, 3, 4, 5, 0xff}, mem{1: hello}, `rdi=0x1 | rsi=0x2 | rdx=0x3 | r10=0x4 | r8=0x5 | r9=0xff`},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, strings.Join(lang.DescribeSyscall(tc.num, tc.args, tc.mem), " | "))
		})
	}
}
