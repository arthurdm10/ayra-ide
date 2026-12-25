In C, an if says when to run a block. In assembly, a jump says when to skip one. That is why the condition is usually turned around in translation.

```c
if (a == b) {
    r = 1;
} else {
    r = 2;
}
```

With a in rdi, b in rsi and r in rax, it becomes this:

```asm gas
    cmp rdi, rsi
    jne different  # to the else
    mov rax, 1
    jmp finished   # skip else
different:
    mov rax, 2
finished:
```

```asm nasm
    cmp rdi, rsi
    jne different  ; to the else
    mov rax, 1
    jmp finished   ; skip else
different:
    mov rax, 2
finished:
```

The C code tests for equal and the jump tests for not equal. When the values are equal, jne is not taken and execution falls into the first block, which sits directly below. The jmp instruction always jumps and looks at no flags. Without it, the first block would run on into the second and r would end up as 2 every time.

An if with no else is shorter. It needs one conditional jump over the body and no jmp.

Each condition has an exact opposite. The opposite of < is >=, so equal values have to land on one side or the other:

```text
==  and  !=   je  and  jne
<   and  >=   jl  and  jge
>   and  <=   jg  and  jle
```

Those are the signed jumps. For unsigned numbers the second row is jb and jae, and the third is ja and jbe.
