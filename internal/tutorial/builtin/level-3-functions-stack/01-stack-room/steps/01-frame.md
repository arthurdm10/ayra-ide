A function that runs out of registers needs somewhere to put its values. Labels in .data would work, but there is only one copy of them, so a function that calls itself would overwrite its own values. The stack gives each call its own piece.

Taking room is a subtraction. The stack grows towards lower addresses, so this gives the function 32 bytes:

```asm gas
    sub rsp, 32
    # 32 bytes, from [rsp] up
    add rsp, 32
    ret
```

```asm nasm
    sub rsp, 32
    ; 32 bytes, from [rsp] up
    add rsp, 32
    ret
```

Values kept there are called local variables, or locals. They hold whatever was in that memory before, so a local has no useful value until you store one.

The function in explore.s also uses rbp:

```asm
    push rbp
    mov rbp, rsp
    sub rsp, 32
```

After this rbp stays where it is while rsp may move, and the locals have fixed addresses below it: [rbp - 8], [rbp - 16] and so on. The room between them is the stack frame of the call. rbp belongs to the caller, which is why it is pushed first.

The mirror image at the end is mov rsp, rbp and pop rbp. The first of these gives back all the room at once, however much it was. Compilers often write the pair as one instruction, leave.
