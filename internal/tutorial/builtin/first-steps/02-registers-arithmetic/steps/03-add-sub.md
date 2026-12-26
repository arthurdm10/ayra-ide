You should be paused on the add line. If the program has ended, make explore.s the active tab, press F5 again, and step down to it with F10.

```asm
    add rax, 7
    mov rcx, 3
    sub rax, rcx
```

With mov, the old value of the destination does not matter, because it is overwritten. With add and sub it does. Both read the destination, combine it with the second operand, and write the result back to the destination. In C they would look like this:

```c
rax += 7;
rcx = 3;
rax -= rcx;
```

The order matters for sub. The second operand is taken away from the first, so sub rax, rcx means rax minus rcx. The register on the left changes and the one on the right does not. If you forget what an instruction does, rest the mouse pointer on its name in the editor to read a short description.

There are two predictions here, one on the add line and one on the sub line. Answer each while its line is marked, then press F10. The mov between them has no question, so step over it and check that only rcx and rip changed.

The add and sub lines also change the flags, a set of single bits that describe the last result. Ignore them for now. They are the subject of the next lesson.
