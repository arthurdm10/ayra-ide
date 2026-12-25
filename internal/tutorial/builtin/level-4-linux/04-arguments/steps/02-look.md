The IDE starts the programs of this lesson with the arguments 12, -7 and 30. They come from the args line of the file .asmide.json, and you can do the same in your own projects.

Open explore.s from the Files tab, come back to the Learn tab, and keep explore.s as the active tab. Press F5. The debugger stops at the first instruction:

```asm gas
mov rbx, [rsp]
mov rsi, [rsp + 8]
mov rsi, [rsp + 16]
movzx ecx, byte ptr [rsi]
```

```asm nasm
mov rbx, [rsp]
mov rsi, [rsp + 8]
mov rsi, [rsp + 16]
movzx ecx, byte [rsi]
```

Answer the first question there. Then press F10 until the movzx. rsi holds the address of argv[1], and the line loads the first byte of that text. The character '0' is 48.
