Open explore.s from the Files tab, come back to the Learn tab, and keep explore.s as the active tab. It puts 10 in rbx and 20 in rcx and then calls times_100, which uses both:

```asm
times_100:
    push rbx
    mov rbx, rdi
    mov rcx, 100
    imul rbx, rcx
    mov rax, rbx
    pop rbx
    ret
```

Press F5, then F10 until the first call. Read the function, answer, and press F10 to run the whole call. Then go on to the second call and do the same.
