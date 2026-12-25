Open explore.s from the Files tab, come back to the Learn tab, and keep explore.s as the active tab. It stores one byte, -5, under the name small, and loads it several times. Press F5, then F10 once to fill rax with a pattern of ones:

```asm gas
mov rax, 0x1111111111111111
mov al, [rip + small]
movzx eax, byte ptr [rip+small]
```

```asm nasm
mov rax, 0x1111111111111111
mov al, [rel small]
movzx eax, byte [rel small]
```

In hexadecimal the byte is 0xfb. The first load is a plain mov into al, which you met in First steps. Think about the other seven bytes of rax before you answer, and type the prediction in hexadecimal.

The second load goes to eax. Two things happen to rax there: movzx fills the rest of eax with zeros, and writing eax clears the half above it.
