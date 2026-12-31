package lang

import (
	"bytes"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
)

// SyscallSpec defines one Linux x86-64 ABI syscall entry (UAPI unistd_64.h).
type SyscallSpec struct {
	Number     int
	Name       string   // e.g. "exit", "write", "read"
	Args       []string // ordered register-bound params, e.g. ["rdi=status"]
	ShortLabel string   // concise annotation, e.g. "exit(rdi)"
	Signature  string   // full signature, e.g. "exit(int status=rdi) -> noreturn"
}

// SyscallHint links a static `mov eax, N` (or `xor eax, eax`) load to a
// following `syscall` within the same basic block.
type SyscallHint struct {
	SyscallLine int // 1-based line of `syscall`
	LoadLine    int // 1-based line setting rax/eax (0 if same line)
	Spec        SyscallSpec
}

var linuxSyscalls = map[int]SyscallSpec{
	0:   {0, "read", []string{"rdi=fd", "rsi=buf", "rdx=count"}, "read(rdi, rsi, rdx)", "read(int fd=rdi, void *buf=rsi, size_t count=rdx) -> ssize_t"},
	1:   {1, "write", []string{"rdi=fd", "rsi=buf", "rdx=count"}, "write(rdi, rsi, rdx)", "write(int fd=rdi, const void *buf=rsi, size_t count=rdx) -> ssize_t"},
	2:   {2, "open", []string{"rdi=pathname", "rsi=flags", "rdx=mode"}, "open(rdi, rsi, rdx)", "open(const char *path=rdi, int flags=rsi, mode_t mode=rdx) -> int"},
	3:   {3, "close", []string{"rdi=fd"}, "close(rdi)", "close(int fd=rdi) -> int"},
	4:   {4, "stat", []string{"rdi=pathname", "rsi=statbuf"}, "stat(rdi, rsi)", "stat(const char *path=rdi, struct stat *buf=rsi) -> int"},
	5:   {5, "fstat", []string{"rdi=fd", "rsi=statbuf"}, "fstat(rdi, rsi)", "fstat(int fd=rdi, struct stat *buf=rsi) -> int"},
	6:   {6, "lstat", []string{"rdi=pathname", "rsi=statbuf"}, "lstat(rdi, rsi)", "lstat(const char *path=rdi, struct stat *buf=rsi) -> int"},
	7:   {7, "poll", []string{"rdi=fds", "rsi=nfds", "rdx=timeout"}, "poll(rdi, rsi, rdx)", "poll(struct pollfd *fds=rdi, nfds_t nfds=rsi, int timeout=rdx) -> int"},
	8:   {8, "lseek", []string{"rdi=fd", "rsi=offset", "rdx=whence"}, "lseek(rdi, rsi, rdx)", "lseek(int fd=rdi, off_t offset=rsi, int whence=rdx) -> off_t"},
	9:   {9, "mmap", []string{"rdi=addr", "rsi=length", "rdx=prot", "r10=flags", "r8=fd", "r9=offset"}, "mmap(rdi, rsi, rdx, r10, r8, r9)", "mmap(void *addr=rdi, size_t len=rsi, int prot=rdx, int flags=r10, int fd=r8, off_t off=r9) -> void*"},
	10:  {10, "mprotect", []string{"rdi=addr", "rsi=len", "rdx=prot"}, "mprotect(rdi, rsi, rdx)", "mprotect(void *addr=rdi, size_t len=rsi, int prot=rdx) -> int"},
	11:  {11, "munmap", []string{"rdi=addr", "rsi=length"}, "munmap(rdi, rsi)", "munmap(void *addr=rdi, size_t len=rsi) -> int"},
	12:  {12, "brk", []string{"rdi=addr"}, "brk(rdi)", "brk(void *addr=rdi) -> void*"},
	13:  {13, "rt_sigaction", []string{"rdi=sig", "rsi=act", "rdx=oact", "r10=sigsetsize"}, "rt_sigaction(rdi, rsi, rdx, r10)", "rt_sigaction(int sig=rdi, const struct sigaction *act=rsi, struct sigaction *oact=rdx, size_t sz=r10) -> int"},
	14:  {14, "rt_sigprocmask", []string{"rdi=how", "rsi=set", "rdx=oset", "r10=sigsetsize"}, "rt_sigprocmask(rdi, rsi, rdx, r10)", "rt_sigprocmask(int how=rdi, const sigset_t *set=rsi, sigset_t *oset=rdx, size_t sz=r10) -> int"},
	15:  {15, "rt_sigreturn", nil, "rt_sigreturn()", "rt_sigreturn() -> noreturn"},
	16:  {16, "ioctl", []string{"rdi=fd", "rsi=request", "rdx=arg"}, "ioctl(rdi, rsi, rdx)", "ioctl(int fd=rdi, unsigned long req=rsi, void *arg=rdx) -> int"},
	20:  {20, "writev", []string{"rdi=fd", "rsi=iov", "rdx=iovcnt"}, "writev(rdi, rsi, rdx)", "writev(int fd=rdi, const struct iovec *iov=rsi, int iovcnt=rdx) -> ssize_t"},
	21:  {21, "access", []string{"rdi=pathname", "rsi=mode"}, "access(rdi, rsi)", "access(const char *path=rdi, int mode=rsi) -> int"},
	22:  {22, "pipe", []string{"rdi=pipefd"}, "pipe(rdi)", "pipe(int pipefd[2]=rdi) -> int"},
	24:  {24, "sched_yield", nil, "sched_yield()", "sched_yield() -> int"},
	32:  {32, "dup", []string{"rdi=oldfd"}, "dup(rdi)", "dup(int oldfd=rdi) -> int"},
	33:  {33, "dup2", []string{"rdi=oldfd", "rsi=newfd"}, "dup2(rdi, rsi)", "dup2(int oldfd=rdi, int newfd=rsi) -> int"},
	35:  {35, "nanosleep", []string{"rdi=req", "rsi=rem"}, "nanosleep(rdi, rsi)", "nanosleep(const struct timespec *req=rdi, struct timespec *rem=rsi) -> int"},
	39:  {39, "getpid", nil, "getpid()", "getpid() -> pid_t"},
	41:  {41, "socket", []string{"rdi=domain", "rsi=type", "rdx=protocol"}, "socket(rdi, rsi, rdx)", "socket(int domain=rdi, int type=rsi, int protocol=rdx) -> int"},
	42:  {42, "connect", []string{"rdi=sockfd", "rsi=addr", "rdx=addrlen"}, "connect(rdi, rsi, rdx)", "connect(int fd=rdi, const struct sockaddr *addr=rsi, socklen_t len=rdx) -> int"},
	43:  {43, "accept", []string{"rdi=sockfd", "rsi=addr", "rdx=addrlen"}, "accept(rdi, rsi, rdx)", "accept(int fd=rdi, struct sockaddr *addr=rsi, socklen_t *len=rdx) -> int"},
	44:  {44, "sendto", []string{"rdi=fd", "rsi=buf", "rdx=len", "r10=flags", "r8=dest", "r9=addrlen"}, "sendto(rdi, rsi, rdx, r10, r8, r9)", "sendto(int fd=rdi, const void *buf=rsi, size_t len=rdx, int flags=r10, const struct sockaddr *dest=r8, socklen_t len=r9) -> ssize_t"},
	45:  {45, "recvfrom", []string{"rdi=fd", "rsi=buf", "rdx=len", "r10=flags", "r8=src", "r9=addrlen"}, "recvfrom(rdi, rsi, rdx, r10, r8, r9)", "recvfrom(int fd=rdi, void *buf=rsi, size_t len=rdx, int flags=r10, struct sockaddr *src=r8, socklen_t *len=r9) -> ssize_t"},
	49:  {49, "bind", []string{"rdi=sockfd", "rsi=addr", "rdx=addrlen"}, "bind(rdi, rsi, rdx)", "bind(int fd=rdi, const struct sockaddr *addr=rsi, socklen_t len=rdx) -> int"},
	50:  {50, "listen", []string{"rdi=sockfd", "rsi=backlog"}, "listen(rdi, rsi)", "listen(int fd=rdi, int backlog=rsi) -> int"},
	56:  {56, "clone", []string{"rdi=flags", "rsi=stack", "rdx=ptid", "r10=ctid", "r8=tls"}, "clone(rdi, rsi, rdx, r10, r8)", "clone(unsigned long flags=rdi, void *stack=rsi, int *ptid=rdx, int *ctid=r10, unsigned long tls=r8) -> long"},
	57:  {57, "fork", nil, "fork()", "fork() -> pid_t"},
	58:  {58, "vfork", nil, "vfork()", "vfork() -> pid_t"},
	59:  {59, "execve", []string{"rdi=pathname", "rsi=argv", "rdx=envp"}, "execve(rdi, rsi, rdx)", "execve(const char *path=rdi, char *const argv[]=rsi, char *const envp[]=rdx) -> int"},
	60:  {60, "exit", []string{"rdi=status"}, "exit(rdi)", "exit(int status=rdi) -> noreturn"},
	61:  {61, "wait4", []string{"rdi=pid", "rsi=wstatus", "rdx=options", "r10=rusage"}, "wait4(rdi, rsi, rdx, r10)", "wait4(pid_t pid=rdi, int *status=rsi, int opts=rdx, struct rusage *ru=r10) -> pid_t"},
	62:  {62, "kill", []string{"rdi=pid", "rsi=sig"}, "kill(rdi, rsi)", "kill(pid_t pid=rdi, int sig=rsi) -> int"},
	63:  {63, "uname", []string{"rdi=buf"}, "uname(rdi)", "uname(struct utsname *buf=rdi) -> int"},
	72:  {72, "fcntl", []string{"rdi=fd", "rsi=cmd", "rdx=arg"}, "fcntl(rdi, rsi, rdx)", "fcntl(int fd=rdi, int cmd=rsi, long arg=rdx) -> int"},
	79:  {79, "getcwd", []string{"rdi=buf", "rsi=size"}, "getcwd(rdi, rsi)", "getcwd(char *buf=rdi, size_t size=rsi) -> long"},
	80:  {80, "chdir", []string{"rdi=path"}, "chdir(rdi)", "chdir(const char *path=rdi) -> int"},
	83:  {83, "mkdir", []string{"rdi=pathname", "rsi=mode"}, "mkdir(rdi, rsi)", "mkdir(const char *path=rdi, mode_t mode=rsi) -> int"},
	84:  {84, "rmdir", []string{"rdi=pathname"}, "rmdir(rdi)", "rmdir(const char *path=rdi) -> int"},
	87:  {87, "unlink", []string{"rdi=pathname"}, "unlink(rdi)", "unlink(const char *path=rdi) -> int"},
	96:  {96, "gettimeofday", []string{"rdi=tv", "rsi=tz"}, "gettimeofday(rdi, rsi)", "gettimeofday(struct timeval *tv=rdi, struct timezone *tz=rsi) -> int"},
	102: {102, "getuid", nil, "getuid()", "getuid() -> uid_t"},
	104: {104, "getgid", nil, "getgid()", "getgid() -> gid_t"},
	158: {158, "arch_prctl", []string{"rdi=code", "rsi=addr"}, "arch_prctl(rdi, rsi)", "arch_prctl(int code=rdi, unsigned long addr=rsi) -> int"},
	186: {186, "gettid", nil, "gettid()", "gettid() -> pid_t"},
	202: {202, "futex", []string{"rdi=uaddr", "rsi=op", "rdx=val", "r10=timeout", "r8=uaddr2", "r9=val3"}, "futex(rdi, rsi, rdx, r10, r8, r9)", "futex(uint32_t *uaddr=rdi, int op=rsi, uint32_t val=rdx, const struct timespec *to=r10, uint32_t *u2=r8, uint32_t v3=r9) -> long"},
	228: {228, "clock_gettime", []string{"rdi=clockid", "rsi=tp"}, "clock_gettime(rdi, rsi)", "clock_gettime(clockid_t id=rdi, struct timespec *tp=rsi) -> int"},
	231: {231, "exit_group", []string{"rdi=status"}, "exit_group(rdi)", "exit_group(int status=rdi) -> noreturn"},
	234: {234, "tgkill", []string{"rdi=tgid", "rsi=tid", "rdx=sig"}, "tgkill(rdi, rsi, rdx)", "tgkill(pid_t tgid=rdi, pid_t tid=rsi, int sig=rdx) -> int"},
	257: {257, "openat", []string{"rdi=dirfd", "rsi=pathname", "rdx=flags", "r10=mode"}, "openat(rdi, rsi, rdx, r10)", "openat(int dirfd=rdi, const char *path=rsi, int flags=rdx, mode_t mode=r10) -> int"},
	262: {262, "newfstatat", []string{"rdi=dirfd", "rsi=pathname", "rdx=statbuf", "r10=flags"}, "newfstatat(rdi, rsi, rdx, r10)", "newfstatat(int dirfd=rdi, const char *path=rsi, struct stat *buf=rdx, int flags=r10) -> int"},
	293: {293, "pipe2", []string{"rdi=pipefd", "rsi=flags"}, "pipe2(rdi, rsi)", "pipe2(int pipefd[2]=rdi, int flags=rsi) -> int"},
	318: {318, "getrandom", []string{"rdi=buf", "rsi=buflen", "rdx=flags"}, "getrandom(rdi, rsi, rdx)", "getrandom(void *buf=rdi, size_t buflen=rsi, unsigned int flags=rdx) -> ssize_t"},
	435: {435, "clone3", []string{"rdi=cl_args", "rsi=size"}, "clone3(rdi, rsi)", "clone3(struct clone_args *args=rdi, size_t size=rsi) -> long"},
}

// LookupSyscall returns the Linux x86-64 ABI spec for syscall number num.
func LookupSyscall(num int) (SyscallSpec, bool) {
	spec, ok := linuxSyscalls[num]
	return spec, ok
}

// argKind says how the value of a syscall argument reads.
type argKind struct {
	form  argForm
	len   int        // formBuffer: the index of the argument that holds its length
	flags []flagName // formFlags
}

type argForm uint8

const (
	formHex    argForm = iota // an address, or a value with no better reading
	formInt                   // a C int
	formSize                  // an unsigned 64-bit count
	formOffset                // a signed 64-bit offset
	formMode                  // file permissions, in octal
	formFD                    // a file descriptor, or AT_FDCWD
	formString                // the address of a string that ends in a NUL
	formBuffer                // the address of bytes the call reads
	formFlags
)

// flagName names the bits of mask when they hold value: one flag, several that
// have a name together, or a field with one of several values.
type flagName struct {
	mask, value uint64
	name        string
}

const wholeValue = ^uint64(0) // the mask of an argument that is no set of bits

// The values are those of the x86-64 kernel headers (uapi asm-generic/fcntl.h,
// linux/fcntl.h, asm-generic/mman-common.h, linux/mman.h, linux/fs.h,
// linux/time.h, linux/random.h, asm/signal.h, linux/sched.h, linux/futex.h) and
// of libc for sockets, messages and access. Where names share bits, the one with
// more bits comes first.
var (
	openFlags = []flagName{
		{3, 0, "O_RDONLY"}, {3, 1, "O_WRONLY"}, {3, 2, "O_RDWR"},
		{0x40, 0x40, "O_CREAT"}, {0x80, 0x80, "O_EXCL"}, {0x100, 0x100, "O_NOCTTY"}, {0x200, 0x200, "O_TRUNC"},
		{0x400, 0x400, "O_APPEND"}, {0x800, 0x800, "O_NONBLOCK"},
		{0x101000, 0x101000, "O_SYNC"}, {0x1000, 0x1000, "O_DSYNC"},
		{0x4000, 0x4000, "O_DIRECT"}, {0x8000, 0x8000, "O_LARGEFILE"},
		{0x410000, 0x410000, "O_TMPFILE"}, {0x10000, 0x10000, "O_DIRECTORY"},
		{0x20000, 0x20000, "O_NOFOLLOW"}, {0x40000, 0x40000, "O_NOATIME"}, {0x80000, 0x80000, "O_CLOEXEC"},
		{0x200000, 0x200000, "O_PATH"},
	}
	protFlags = []flagName{{wholeValue, 0, "PROT_NONE"}, {1, 1, "PROT_READ"}, {2, 2, "PROT_WRITE"}, {4, 4, "PROT_EXEC"}}
	mapFlags  = []flagName{
		{0xf, 1, "MAP_SHARED"}, {0xf, 2, "MAP_PRIVATE"}, {0xf, 3, "MAP_SHARED_VALIDATE"},
		{0x10, 0x10, "MAP_FIXED"}, {0x20, 0x20, "MAP_ANONYMOUS"}, {0x40, 0x40, "MAP_32BIT"},
		{0x100, 0x100, "MAP_GROWSDOWN"}, {0x2000, 0x2000, "MAP_LOCKED"}, {0x4000, 0x4000, "MAP_NORESERVE"},
		{0x8000, 0x8000, "MAP_POPULATE"}, {0x10000, 0x10000, "MAP_NONBLOCK"}, {0x20000, 0x20000, "MAP_STACK"},
		{0x40000, 0x40000, "MAP_HUGETLB"}, {0x100000, 0x100000, "MAP_FIXED_NOREPLACE"},
	}
	whenceValues = []flagName{
		{wholeValue, 0, "SEEK_SET"}, {wholeValue, 1, "SEEK_CUR"}, {wholeValue, 2, "SEEK_END"},
		{wholeValue, 3, "SEEK_DATA"}, {wholeValue, 4, "SEEK_HOLE"},
	}
	accessFlags = []flagName{{wholeValue, 0, "F_OK"}, {4, 4, "R_OK"}, {2, 2, "W_OK"}, {1, 1, "X_OK"}}
	statFlags   = []flagName{{0x100, 0x100, "AT_SYMLINK_NOFOLLOW"}, {0x800, 0x800, "AT_NO_AUTOMOUNT"}, {0x1000, 0x1000, "AT_EMPTY_PATH"}}
	domains     = []flagName{{wholeValue, 1, "AF_UNIX"}, {wholeValue, 2, "AF_INET"}, {wholeValue, 10, "AF_INET6"}}
	socketTypes = []flagName{
		{0xf, 1, "SOCK_STREAM"}, {0xf, 2, "SOCK_DGRAM"}, {0xf, 3, "SOCK_RAW"}, {0xf, 5, "SOCK_SEQPACKET"},
		{0x800, 0x800, "SOCK_NONBLOCK"}, {0x80000, 0x80000, "SOCK_CLOEXEC"},
	}
	clocks = []flagName{
		{wholeValue, 0, "CLOCK_REALTIME"}, {wholeValue, 1, "CLOCK_MONOTONIC"},
		{wholeValue, 2, "CLOCK_PROCESS_CPUTIME_ID"}, {wholeValue, 3, "CLOCK_THREAD_CPUTIME_ID"},
		{wholeValue, 4, "CLOCK_MONOTONIC_RAW"}, {wholeValue, 7, "CLOCK_BOOTTIME"},
	}
	randomFlags = []flagName{{1, 1, "GRND_NONBLOCK"}, {2, 2, "GRND_RANDOM"}, {4, 4, "GRND_INSECURE"}}
	signals     = signalFlags(wholeValue)
	// The low byte is the signal the child sends when it ends. The flags above
	// bit 31 belong to clone3, so clone does not name them.
	cloneFlags = append([]flagName{
		{0x100, 0x100, "CLONE_VM"}, {0x200, 0x200, "CLONE_FS"}, {0x400, 0x400, "CLONE_FILES"},
		{0x800, 0x800, "CLONE_SIGHAND"}, {0x1000, 0x1000, "CLONE_PIDFD"}, {0x2000, 0x2000, "CLONE_PTRACE"},
		{0x4000, 0x4000, "CLONE_VFORK"}, {0x8000, 0x8000, "CLONE_PARENT"}, {0x10000, 0x10000, "CLONE_THREAD"},
		{0x20000, 0x20000, "CLONE_NEWNS"}, {0x40000, 0x40000, "CLONE_SYSVSEM"}, {0x80000, 0x80000, "CLONE_SETTLS"},
		{0x100000, 0x100000, "CLONE_PARENT_SETTID"}, {0x200000, 0x200000, "CLONE_CHILD_CLEARTID"},
		{0x400000, 0x400000, "CLONE_DETACHED"}, {0x800000, 0x800000, "CLONE_UNTRACED"},
		{0x1000000, 0x1000000, "CLONE_CHILD_SETTID"}, {0x2000000, 0x2000000, "CLONE_NEWCGROUP"},
		{0x4000000, 0x4000000, "CLONE_NEWUTS"}, {0x8000000, 0x8000000, "CLONE_NEWIPC"},
		{0x10000000, 0x10000000, "CLONE_NEWUSER"}, {0x20000000, 0x20000000, "CLONE_NEWPID"},
		{0x40000000, 0x40000000, "CLONE_NEWNET"}, {0x80000000, 0x80000000, "CLONE_IO"},
	}, signalFlags(0xff)...)
	// FUTEX_WAIT is 0, so it must come first: a matched command clears its field,
	// which would match 0 again.
	futexOps = []flagName{
		{0x7f, 0, "FUTEX_WAIT"}, {0x7f, 1, "FUTEX_WAKE"}, {0x7f, 2, "FUTEX_FD"}, {0x7f, 3, "FUTEX_REQUEUE"},
		{0x7f, 4, "FUTEX_CMP_REQUEUE"}, {0x7f, 5, "FUTEX_WAKE_OP"}, {0x7f, 6, "FUTEX_LOCK_PI"},
		{0x7f, 7, "FUTEX_UNLOCK_PI"}, {0x7f, 8, "FUTEX_TRYLOCK_PI"}, {0x7f, 9, "FUTEX_WAIT_BITSET"},
		{0x7f, 10, "FUTEX_WAKE_BITSET"}, {0x7f, 11, "FUTEX_WAIT_REQUEUE_PI"},
		{0x7f, 12, "FUTEX_CMP_REQUEUE_PI"}, {0x7f, 13, "FUTEX_LOCK_PI2"},
		{0x80, 0x80, "FUTEX_PRIVATE_FLAG"}, {0x100, 0x100, "FUTEX_CLOCK_REALTIME"},
	}
	fcntlCommands = []flagName{
		{wholeValue, 0, "F_DUPFD"}, {wholeValue, 1, "F_GETFD"}, {wholeValue, 2, "F_SETFD"},
		{wholeValue, 3, "F_GETFL"}, {wholeValue, 4, "F_SETFL"}, {wholeValue, 5, "F_GETLK"},
		{wholeValue, 6, "F_SETLK"}, {wholeValue, 7, "F_SETLKW"}, {wholeValue, 8, "F_SETOWN"},
		{wholeValue, 9, "F_GETOWN"}, {wholeValue, 10, "F_SETSIG"}, {wholeValue, 11, "F_GETSIG"},
		{wholeValue, 15, "F_SETOWN_EX"}, {wholeValue, 16, "F_GETOWN_EX"}, {wholeValue, 17, "F_GETOWNER_UIDS"},
		{wholeValue, 36, "F_OFD_GETLK"}, {wholeValue, 37, "F_OFD_SETLK"}, {wholeValue, 38, "F_OFD_SETLKW"},
		{wholeValue, 1024, "F_SETLEASE"}, {wholeValue, 1025, "F_GETLEASE"}, {wholeValue, 1026, "F_NOTIFY"},
		{wholeValue, 1027, "F_DUPFD_QUERY"}, {wholeValue, 1028, "F_CREATED_QUERY"},
		{wholeValue, 1029, "F_CANCELLK"}, {wholeValue, 1030, "F_DUPFD_CLOEXEC"},
		{wholeValue, 1031, "F_SETPIPE_SZ"}, {wholeValue, 1032, "F_GETPIPE_SZ"},
		{wholeValue, 1033, "F_ADD_SEALS"}, {wholeValue, 1034, "F_GET_SEALS"},
		{wholeValue, 1035, "F_GET_RW_HINT"}, {wholeValue, 1036, "F_SET_RW_HINT"},
		{wholeValue, 1037, "F_GET_FILE_RW_HINT"}, {wholeValue, 1038, "F_SET_FILE_RW_HINT"},
		{wholeValue, 1039, "F_GETDELEG"}, {wholeValue, 1040, "F_SETDELEG"},
	}
	// Not openFlags: pipe2 has no access mode, and 0x80 means something else.
	pipeFlags = []flagName{
		{0x80, 0x80, "O_NOTIFICATION_PIPE"}, {0x800, 0x800, "O_NONBLOCK"},
		{0x4000, 0x4000, "O_DIRECT"}, {0x80000, 0x80000, "O_CLOEXEC"},
	}
	msgFlags = []flagName{
		{0x1, 0x1, "MSG_OOB"}, {0x2, 0x2, "MSG_PEEK"}, {0x4, 0x4, "MSG_DONTROUTE"}, {0x8, 0x8, "MSG_CTRUNC"},
		{0x10, 0x10, "MSG_PROXY"}, {0x20, 0x20, "MSG_TRUNC"}, {0x40, 0x40, "MSG_DONTWAIT"}, {0x80, 0x80, "MSG_EOR"},
		{0x100, 0x100, "MSG_WAITALL"}, {0x200, 0x200, "MSG_FIN"}, {0x400, 0x400, "MSG_SYN"},
		{0x800, 0x800, "MSG_CONFIRM"}, {0x1000, 0x1000, "MSG_RST"}, {0x2000, 0x2000, "MSG_ERRQUEUE"},
		{0x4000, 0x4000, "MSG_NOSIGNAL"}, {0x8000, 0x8000, "MSG_MORE"}, {0x10000, 0x10000, "MSG_WAITFORONE"},
		{0x40000, 0x40000, "MSG_BATCH"}, {0x2000000, 0x2000000, "MSG_SOCK_DEVMEM"},
		{0x4000000, 0x4000000, "MSG_ZEROCOPY"}, {0x20000000, 0x20000000, "MSG_FASTOPEN"},
		{0x40000000, 0x40000000, "MSG_CMSG_CLOEXEC"},
	}
)

var (
	argHex    = argKind{}
	argInt    = argKind{form: formInt}
	argSize   = argKind{form: formSize}
	argOffset = argKind{form: formOffset}
	argMode   = argKind{form: formMode}
	argFD     = argKind{form: formFD}
	argString = argKind{form: formString}
)

func argBuffer(length int) argKind      { return argKind{form: formBuffer, len: length} }
func argFlags(names []flagName) argKind { return argKind{form: formFlags, flags: names} }

// signalFlags names the signal number under mask. Signal 0 only checks that a
// process exists, and the real-time signals from 32 up have no fixed name, so
// neither is named.
func signalFlags(mask uint64) []flagName {
	names := [...]string{
		"SIGHUP", "SIGINT", "SIGQUIT", "SIGILL", "SIGTRAP", "SIGABRT", "SIGBUS", "SIGFPE", "SIGKILL", "SIGUSR1",
		"SIGSEGV", "SIGUSR2", "SIGPIPE", "SIGALRM", "SIGTERM", "SIGSTKFLT", "SIGCHLD", "SIGCONT", "SIGSTOP", "SIGTSTP",
		"SIGTTIN", "SIGTTOU", "SIGURG", "SIGXCPU", "SIGXFSZ", "SIGVTALRM", "SIGPROF", "SIGWINCH", "SIGIO", "SIGPWR",
		"SIGSYS",
	}
	flags := make([]flagName, len(names))
	for i, name := range names {
		flags[i] = flagName{mask, uint64(i + 1), name}
	}
	return flags
}

// syscallArgKinds says how the arguments of the common calls of linuxSyscalls
// read, in the order of SyscallSpec.Args. A buffer that the call fills is
// argHex, since it holds nothing yet.
var syscallArgKinds = map[int][]argKind{
	0:   {argFD, argHex, argSize},
	1:   {argFD, argBuffer(2), argSize},
	2:   {argString, argFlags(openFlags), argMode},
	3:   {argFD},
	4:   {argString, argHex},
	5:   {argFD, argHex},
	6:   {argString, argHex},
	8:   {argFD, argOffset, argFlags(whenceValues)},
	9:   {argHex, argSize, argFlags(protFlags), argFlags(mapFlags), argFD, argOffset},
	10:  {argHex, argSize, argFlags(protFlags)},
	11:  {argHex, argSize},
	13:  {argFlags(signals)},
	16:  {argFD, argHex, argHex},
	20:  {argFD, argHex, argSize},
	21:  {argString, argFlags(accessFlags)},
	32:  {argFD},
	33:  {argFD, argFD},
	41:  {argFlags(domains), argFlags(socketTypes), argInt},
	42:  {argFD, argHex, argInt},
	43:  {argFD, argHex, argHex},
	44:  {argFD, argBuffer(2), argSize, argFlags(msgFlags), argHex, argInt},
	45:  {argFD, argHex, argSize, argFlags(msgFlags), argHex, argHex},
	49:  {argFD, argHex, argInt},
	50:  {argFD, argInt},
	56:  {argFlags(cloneFlags)},
	59:  {argString, argHex, argHex},
	60:  {argInt},
	61:  {argInt, argHex, argHex, argHex},
	62:  {argInt, argFlags(signals)},
	72:  {argFD, argFlags(fcntlCommands), argHex},
	79:  {argHex, argSize},
	80:  {argString},
	83:  {argString, argMode},
	84:  {argString},
	87:  {argString},
	202: {argHex, argFlags(futexOps)},
	228: {argFlags(clocks), argHex},
	231: {argInt},
	234: {argInt, argInt, argFlags(signals)},
	257: {argFD, argString, argFlags(openFlags), argMode},
	262: {argFD, argString, argHex, argFlags(statFlags)},
	293: {argHex, argFlags(pipeFlags)},
	318: {argHex, argSize, argFlags(randomFlags)},
}

// DescribeSyscall returns one text for each argument of call num, such as
// `rsi buf=0x402000 "Hello\n"`. args are the values of rdi, rsi, rdx, r10, r8
// and r9, and mem the bytes read at those that are addresses. What the tables do
// not know stays hexadecimal, and a call they do not have lists all six
// registers. Text that goes on after the bytes given ends in "…".
func DescribeSyscall(num int, args [6]uint64, mem [6][]byte) []string {
	spec, ok := linuxSyscalls[num]
	if !ok {
		out := make([]string, len(args))
		for i, reg := range [...]string{"rdi", "rsi", "rdx", "r10", "r8", "r9"} {
			out[i] = fmt.Sprintf("%s=0x%x", reg, args[i])
		}
		return out
	}
	kinds := syscallArgKinds[num]
	out := make([]string, len(spec.Args))
	for i, arg := range spec.Args {
		kind := argHex
		if i < len(kinds) {
			kind = kinds[i]
		}
		reg, name, _ := strings.Cut(arg, "=")
		out[i] = reg + " " + name + "=" + kind.text(args[i], mem[i], args[kind.len])
	}
	return out
}

// text returns v as k reads it. mem is what was read at v, and length the value
// of the argument with the length of a buffer.
func (k argKind) text(v uint64, mem []byte, length uint64) string {
	hex := "0x" + strconv.FormatUint(v, 16)
	switch k.form {
	case formInt, formFD:
		n := int32(v)
		text := strconv.Itoa(int(n))
		if k.form == formFD {
			switch n {
			case 0:
				text += " (stdin)"
			case 1:
				text += " (stdout)"
			case 2:
				text += " (stderr)"
			case -100:
				text += " (AT_FDCWD)"
			}
		}
		if v != uint64(uint32(n)) && v != uint64(int64(n)) { // the kernel ignores the upper half
			text += " (" + hex + ")"
		}
		return text
	case formSize:
		text := strconv.FormatUint(v, 10)
		if v > math.MaxUint32 { // most likely a negative number
			text += " (" + hex + ")"
		}
		return text
	case formOffset:
		return strconv.FormatInt(int64(v), 10)
	case formMode:
		if v <= 0o7777 {
			return fmt.Sprintf("%#o", v)
		}
	case formString:
		if end := bytes.IndexByte(mem, 0); end >= 0 {
			return hex + " " + strconv.Quote(string(mem[:end]))
		}
		if mem != nil {
			return hex + " " + strconv.Quote(string(mem)) + "…"
		}
	case formBuffer:
		if mem != nil && length <= uint64(len(mem)) {
			return hex + " " + strconv.Quote(string(mem[:length]))
		}
		if mem != nil {
			return hex + " " + strconv.Quote(string(mem)) + "…"
		}
	case formFlags:
		return flagText(v, k.flags)
	}
	return hex
}

// flagText joins the names of the flags in v with "|", and adds the bits
// without a name as one number.
func flagText(v uint64, names []flagName) string {
	var parts []string
	rest := v
	for _, f := range names {
		if rest&f.mask == f.value {
			parts = append(parts, f.name)
			rest &^= f.mask
		}
	}
	if rest != 0 || len(parts) == 0 {
		parts = append(parts, "0x"+strconv.FormatUint(rest, 16))
	}
	return strings.Join(parts, "|")
}

// AnalyzeSyscalls performs a lightweight basic-block constant propagation over
// rax/eax/ax/al to annotate static Linux x86-64 syscall sites in Intel or AT&T
// syntax. Control-flow instructions, labels, and non-constant writes to rax
// invalidate the tracked value. flavor gives the operand order, and assembler
// decides what is a literal, a comment and a statement.
func AnalyzeSyscalls(src string, flavor SyntaxFlavor, assembler string) []SyscallHint {
	return syscallHints([]syscallFacts{readSyscallFacts(dialectOf(assembler, ""), flavor, src)}, flavor)
}

// syscallEventKind is what a syscallEvent says.
type syscallEventKind uint8

const (
	raxForgotten    syscallEventKind = iota // rax may hold anything from here on
	raxLoaded                               // rax holds what syscallEvent.text says
	raxZeroed                               // rax holds 0
	syscallMade                             // a syscall, which also forgets rax
	constantDefined                         // the constant syscallEvent.text is syscallEvent.value
)

// syscallEvent is one thing in a source that decides about syscall hints.
type syscallEvent struct {
	text  string
	value int64
	line  int32 // from 0, in its block
	kind  syscallEventKind
}

// syscallFacts is what syscall hints need to know of a block of source.
type syscallFacts struct {
	lines  int
	events []syscallEvent // in order, none for most lines
}

func (f syscallFacts) equal(o syscallFacts) bool {
	return f.lines == o.lines && slices.Equal(f.events, o.events)
}

// SyscallCache gives the hints of AnalyzeSyscalls for a source that is edited,
// reading only the lines that changed. The zero value is ready to use. It is not
// safe for concurrent use.
type SyscallCache struct {
	blocks blockCache[syscallFacts]
	flavor SyntaxFlavor
	hints  []SyscallHint
}

// Update returns the hints of src, which the caller must not change.
func (c *SyscallCache) Update(src string, flavor SyntaxFlavor, assembler string) []SyscallHint {
	rules := dialectOf(assembler, "")
	turned := flavor != c.flavor
	c.flavor = flavor
	change := c.blocks.update(rules, src, turned, func(block string) syscallFacts { return readSyscallFacts(rules, flavor, block) })
	if change.new == 0 {
		return c.hints
	}
	// The flavor also decides what an operand says.
	if turned || !slices.EqualFunc(c.blocks.cut, c.blocks.facts[change.first:change.first+change.new], syscallFacts.equal) {
		c.hints = syscallHints(c.blocks.facts, flavor)
	}
	return c.hints
}

// readSyscallFacts reads the facts of block.
func readSyscallFacts(rules dialect, flavor SyntaxFlavor, block string) syscallFacts {
	facts := syscallFacts{lines: strings.Count(block, "\n") + 1}
	forgotten := false // rax is, at this place in the block
	for ln, st := range statements(rules, block) {
		add := func(kind syscallEventKind, text string, value int64) {
			facts.events = append(facts.events, syscallEvent{kind: kind, text: text, value: value, line: int32(ln.num - 1)})
		}
		forget := func() {
			if !forgotten {
				add(raxForgotten, "", 0)
			}
			forgotten = true
		}
		line := strings.TrimSpace(st.code)
		if line == "" {
			continue
		}
		if name, value, ok := numericConst(line); ok {
			add(constantDefined, name, value)
		}

		// Any label starts a new basic block, clearing tracked rax state.
		if colon := findLabelColon(line); colon >= 0 {
			forget()
			line = strings.TrimSpace(line[colon+1:])
			if line == "" {
				continue
			}
		}

		op, rest := splitFirstWord(line)
		opLower := strings.ToLower(op)
		if opLower == "syscall" {
			add(syscallMade, "", 0)
			forgotten = true
			continue
		}

		// Control flow clobbers or merges rax state.
		if isControlFlow(opLower) {
			forget()
			continue
		}

		// Zero-operand instructions that modify rax invalidate tracking.
		switch opLower {
		case "cpuid", "rdtsc", "rdtscp":
			forget()
			continue
		}

		// Every other instruction can only forget the value of rax.
		if forgotten && !mayLoadRAX(opLower) {
			continue
		}

		args := splitOperands(rest, rules)
		if len(args) == 0 {
			continue
		}

		switch opLower {
		case "xor", "xorb", "xorw", "xorl", "xorq", "sub", "subb", "subw", "subl", "subq":
			if len(args) == 2 && isRAXFamily(args[0]) && strings.EqualFold(strings.TrimSpace(args[0]), strings.TrimSpace(args[1])) {
				add(raxZeroed, "", 0)
				forgotten = false
				continue
			}
		case "mov", "movb", "movw", "movl", "movq", "movabs", "movabsq":
			if len(args) == 2 {
				var dst, srcOp string
				if flavor == SyntaxATT || strings.HasPrefix(args[0], "$") || strings.HasPrefix(args[1], "%") {
					srcOp, dst = args[0], args[1]
				} else {
					dst, srcOp = args[0], args[1]
				}
				if isRAXFamily(dst) {
					add(raxLoaded, srcOp, 0)
					forgotten = false
					continue
				}
			}
		}

		// Any other instruction modifying the rax family invalidates tracking.
		if writesRAX(opLower, args, flavor) {
			forget()
		}
	}
	return facts
}

// syscallHints goes through the events of all blocks in order.
func syscallHints(blocks []syscallFacts, flavor SyntaxFlavor) []SyscallHint {
	var (
		consts   map[string]int64 // gathered when a syscall first needs them
		hints    []SyscallHint
		rax      *syscallEvent // what gave rax its value, or nil
		loadLine int
	)
	first := 1 // line of the block
	for i := range blocks {
		for j := range blocks[i].events {
			e := &blocks[i].events[j]
			line := first + int(e.line)
			switch e.kind {
			case raxForgotten:
				rax = nil
			case raxLoaded, raxZeroed:
				rax, loadLine = e, line
			case syscallMade:
				if rax == nil {
					continue
				}
				// An operand is read only here, so that a source whose loads never
				// reach a syscall costs little.
				value, ok := int64(0), true
				if rax.kind == raxLoaded {
					if value, ok = parseConstOperand(rax.text, nil, flavor); !ok {
						// It may name a constant, which can be defined anywhere.
						if consts == nil {
							consts = numericConsts(blocks)
						}
						value, ok = parseConstOperand(rax.text, consts, flavor)
					}
				}
				rax = nil
				spec, known := LookupSyscall(int(value))
				if !ok || !known {
					continue
				}
				if loadLine == line {
					loadLine = 0
				}
				hints = append(hints, SyscallHint{SyscallLine: line, LoadLine: loadLine, Spec: spec})
			}
		}
		first += blocks[i].lines
	}
	return hints
}

// SyscallHintAtLine returns the SyscallHint whose syscall line or load line
// matches 1-based line1.
func SyscallHintAtLine(hints []SyscallHint, line1 int) (SyscallHint, bool) {
	for _, h := range hints {
		if h.SyscallLine == line1 || h.LoadLine == line1 {
			return h, true
		}
	}
	return SyscallHint{}, false
}

// numericConsts returns the constants that blocks define. The last definition of
// a name counts.
func numericConsts(blocks []syscallFacts) map[string]int64 {
	consts := make(map[string]int64)
	for i := range blocks {
		for _, e := range blocks[i].events {
			if e.kind == constantDefined {
				consts[e.text] = e.value
			}
		}
	}
	return consts
}

// numericConst returns the constant that the statement line defines as a number.
func numericConst(line string) (name string, value int64, ok bool) {
	// The first three fields, without a slice for every line.
	var fields [3]string
	n := 0
	for field := range strings.FieldsSeq(line) {
		fields[n] = field
		if n++; n == len(fields) {
			break
		}
	}
	if n < len(fields) {
		return "", 0, false
	}
	if strings.EqualFold(fields[1], "equ") {
		value, ok = parseAsmInt(fields[2])
		return fields[0], value, ok
	}
	if strings.EqualFold(fields[0], ".equ") || strings.EqualFold(fields[0], ".set") || strings.EqualFold(fields[0], "%define") {
		value, ok = parseAsmInt(strings.TrimSuffix(fields[2], ","))
		return strings.TrimSuffix(fields[1], ","), value, ok
	}
	return "", 0, false
}

func parseConstOperand(op string, consts map[string]int64, flavor SyntaxFlavor) (int64, bool) {
	op = strings.TrimSpace(op)
	if trimmed, ok := strings.CutPrefix(op, "$"); ok {
		op = trimmed
	} else if flavor == SyntaxATT {
		return 0, false
	}
	if v, ok := parseAsmInt(op); ok {
		return v, true
	}
	if v, ok := consts[op]; ok {
		return v, true
	}
	return 0, false
}

func parseAsmInt(s string) (int64, bool) {
	s = strings.TrimSpace(strings.ReplaceAll(s, "_", ""))
	if s == "" {
		return 0, false
	}
	if strings.HasSuffix(strings.ToLower(s), "h") && len(s) > 1 {
		v, err := strconv.ParseInt(s[:len(s)-1], 16, 64)
		return v, err == nil
	}
	v, err := strconv.ParseInt(s, 0, 64)
	return v, err == nil
}

func isRAXFamily(op string) bool {
	switch strings.TrimPrefix(strings.ToLower(strings.TrimSpace(op)), "%") {
	case "rax", "eax", "ax", "al":
		return true
	}
	return false
}

func isControlFlow(op string) bool {
	if op == "call" || op == "callq" || op == "ret" || op == "retq" || op == "jmp" || op == "jmpq" {
		return true
	}
	if strings.HasPrefix(op, "loop") {
		return true
	}
	if len(op) >= 2 && op[0] == 'j' {
		switch op {
		case "je", "jz", "jne", "jnz", "jg", "jge", "jl", "jle",
			"ja", "jae", "jb", "jbe", "js", "jns", "jo", "jno",
			"jp", "jpe", "jnp", "jpo", "jrcxz", "jecxz",
			"jc", "jnae", "jnb", "jnc", "jna", "jnbe", "jnge", "jnl", "jng", "jnle":
			return true
		}
	}
	return false
}

func writesRAX(op string, args []string, flavor SyntaxFlavor) bool {
	if op == "pop" || op == "popq" || op == "popw" {
		return len(args) > 0 && isRAXFamily(args[0])
	}
	if op == "mul" || op == "imul" || op == "div" || op == "idiv" || op == "rdtsc" || op == "rdtscp" || op == "cpuid" {
		return true
	}
	dst := args[0]
	if flavor == SyntaxATT && len(args) >= 2 {
		dst = args[len(args)-1]
	}
	return isRAXFamily(dst)
}

func findLabelColon(line string) int {
	for i, r := range line {
		if r == ' ' || r == '\t' || r == ',' {
			return -1
		}
		if r == ':' {
			if i == 0 {
				return -1
			}
			return i
		}
	}
	return -1
}

func splitFirstWord(s string) (word, rest string) {
	s = strings.TrimSpace(s)
	if i := strings.IndexAny(s, " \t"); i >= 0 {
		return s[:i], strings.TrimSpace(s[i+1:])
	}
	return s, ""
}

// mayLoadRAX reports whether the mnemonic op can give rax a known value.
func mayLoadRAX(op string) bool {
	switch op {
	case "xor", "xorb", "xorw", "xorl", "xorq", "sub", "subb", "subw", "subl", "subq",
		"mov", "movb", "movw", "movl", "movq", "movabs", "movabsq":
		return true
	}
	return false
}
