This program does one thing. It ends, and hands a number back to whoever started it. It prints nothing, and it is about the smallest program Linux will run.

Every line of an assembly program is one of three things. {{gas:A directive starts with a dot and}}{{nasm:A directive, such as section or global,}} is an instruction to the assembler itself. A label ends with a colon and names a place in the program. Anything else is an instruction for the processor.

```asm gas
.intel_syntax noprefix
```

```asm nasm
default rel
```

{{gas:This directive picks the notation. With it, an instruction names its destination first, so mov rax, 60 means "put 60 in rax".}}{{nasm:This directive is about how a program finds its data in memory. This one has no data, so the line makes no difference here. Lesson 5 comes back to it.}}

```asm gas
.section .text
.global _start

_start:
```

```asm nasm
section .text
global _start

_start:
```

Code goes in the section called .text. The label _start marks the first instruction to run. You may expect a main, but main belongs to the C library and this program does not use it, so the linker looks for _start instead. {{gas:The .global line makes}}{{nasm:The global line makes}} that name visible to the linker.

```asm
    mov rax, 60
    mov rdi, 0
    syscall
```

{{gas:}}{{nasm:An instruction names its destination first, so mov rax, 60 means "put 60 in rax".}}

A program cannot end on its own. It has to ask the kernel, and that request is a system call. The register rax holds the number of the call you want, and 60 is exit. The register rdi holds the call's first argument, which for exit is the status to report. The syscall instruction hands control to the kernel. For exit, control never comes back.

Text after a {{gas:#}}{{nasm:;}} is a comment. Tags that begin with @, such as @status, are how the lesson finds a line after you have edited the file, so leave them where they are.
