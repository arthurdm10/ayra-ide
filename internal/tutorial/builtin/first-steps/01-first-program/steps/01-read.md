This program does one thing. It ends, and hands a number back to whoever started it. It prints nothing, and it is about the smallest program Linux will run.

Every line of an assembly program is one of three things. A directive starts with a dot and is an instruction to the assembler itself. A label ends with a colon and names a place in the program. Anything else is an instruction for the processor.

```asm
.intel_syntax noprefix
```

This directive picks the notation. With it, an instruction names its destination first, so mov rax, 60 means "put 60 in rax".

```asm
.section .text
.global _start

_start:
```

Code goes in the section called .text. The label _start marks the first instruction to run. You may expect a main, but main belongs to the C library and this program does not use it, so the linker looks for _start instead. The .global line makes that name visible to the linker.

```asm
    mov rax, 60
    mov rdi, 0
    syscall
```

A program cannot end on its own. It has to ask the kernel, and that request is a system call. The register rax holds the number of the call you want, and 60 is exit. The register rdi holds the call's first argument, which for exit is the status to report. The syscall instruction hands control to the kernel. For exit, control never comes back.

Text after a # is a comment. Tags that begin with @, such as @status, are how the lesson finds a line after you have edited the file, so leave them where they are.
