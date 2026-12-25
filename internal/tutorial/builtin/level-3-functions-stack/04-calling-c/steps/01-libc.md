Every Linux system has a C library with hundreds of tested functions, and they follow the rules you already use. The arguments go in rdi, rsi, rdx and so on, and the result comes back in rax. This is a complete call:

```asm gas
    lea rdi, [rip + city]
    call strlen
```

```asm nasm
    lea rdi, [rel city]
    call strlen
```

{{gas:Three}}{{nasm:Four}} things are different in a program that uses the library.

It begins at main. The library has a _start of its own, which prepares things and then calls main. So main is an ordinary function. It has a return address on the stack, it must leave rbx and the others alone, and it ends with ret. The value in eax becomes the exit status.

It is linked by gcc, which adds the library. The project file .asmide.json of this lesson has link_libc set to true for that. If the build says that gcc was not found, install it first.

{{gas:}}{{nasm:NASM has to know which names are defined somewhere else. The line extern strlen in explore.asm says so for strlen, and main.asm has one for printf and one for qsort.}}

And the stack has to be aligned. rsp must be a multiple of 16 just before each call. main itself was called that way, and the call pushed 8 bytes. So rsp is 8 off when main starts, and one push or a sub rsp, 8 puts it right.

Leave main with ret, not with the exit system call. printf collects its text and writes it later, and returning from main makes sure that happens.
