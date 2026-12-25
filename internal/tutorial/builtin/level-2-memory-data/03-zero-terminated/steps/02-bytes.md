Open explore.s from the Files tab, come back to the Learn tab, and keep explore.s as the active tab. It holds the text "Hi!" with .asciz. Press F5, then F10 once to put its address in rbx.

```asm
movzx eax, byte ptr [rbx]
movzx eax, byte ptr [rbx + 3]
```

The first line loads the H. Count from 'A', which is 65, to get its number.

The second loads the byte at offset 3. The text has three characters, at offsets 0, 1 and 2.
