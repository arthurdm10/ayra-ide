A whole page is a lot for a list of three numbers, and a system call takes time. The C library has malloc for that. It gets large pieces from Linux and hands out small parts of them:

```c
void *malloc(size_t bytes);
void free(void *address);
```

The number of bytes goes in rdi and the address comes back in rax. free takes that address and no length, because the library remembers it. After free the memory is no longer yours, even though reading it often still works.

Three things differ from mmap. The memory can hold old values. A failure is not reported with a negative error number. And malloc is a function, so the rules for calls apply: it may change rax, rcx, rdx, rsi, rdi and r8 to r11, and rsp must be a multiple of 16 just before the call.

If the program is still paused, end it with Stop (Shift+F5). Keep explore.s as the active tab and press F5. rsp was a multiple of 16 before main was called, and the call pushed 8 bytes. Press F10 until the push tagged @second-push and answer the first question.

malloc with a wrong stack can go well for years, so the output may not tell you. Count the pushes instead.

Next set a breakpoint with F9 on the line tagged @malloc-huge and press F5. It asks for more bytes than any computer has. Answer the second question there.
