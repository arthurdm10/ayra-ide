A label in .data or .bss gets its size when you write the program, and room on the stack is gone after the ret. Sometimes the size is only known while the program runs, or the memory has to outlive the function that asked for it. Then the program asks for memory as it goes. Memory you get this way is often called the heap.

Linux hands it out with the system call mmap:

```text
rax  9, the number of mmap
rdi  0: Linux picks the address
rsi  how many bytes
rdx  3: read (1) + write (2)
r10  0x22: two flags added up
r8   -1, no file descriptor
r9   0, no position in a file
```

mmap can also show you a file as memory. The flag 0x20, MAP_ANONYMOUS, says that there is no file. The flag 0x02, MAP_PRIVATE, says that changes are for this program only.

Look at the fourth argument. A function takes it in rcx, but a system call takes it in r10. The syscall instruction needs rcx for itself: it saves the address of the next instruction there.

rax holds the address of the memory, or a negative error as with every system call. The address can differ from run to run, so a program has to keep the one it was given.

munmap gives the memory back. It is number 11, with the address in rdi and the number of bytes in rsi. A program that uses the address after that dies with SIGSEGV.

The second half of this lesson uses the C library, so link_libc is true in its .ayra.json and every program here starts at main. System calls work there exactly as they do after _start.
