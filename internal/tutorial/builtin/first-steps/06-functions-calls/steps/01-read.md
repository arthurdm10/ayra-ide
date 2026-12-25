This program adds up the best score of three rounds and exits with the total. Rounds 1 and 2 have three scores each, so they go to a function called max3. Round 3 has only two and goes to max2. The best scores are 91, 64 and 40, so the exit status should be 195.

Press Run (Ctrl+F5). You get 80. The program has two faults: max3 is a stub that always returns 0, and something else is wrong that you will track down later.

A function in assembly is a label with code under it. Two instructions make it usable from more than one place:

```asm gas
    call max3
    mov rbx, rax  # on return
```

```asm nasm
    call max3
    mov rbx, rax  ; on return
```

The call instruction pushes the address of the instruction after it, here the mov, and then jumps to max3. That pushed value is the return address. At the end of the function, ret pops the top of the stack and jumps to whatever address it popped.

An ordinary jmp to max3 would get there too, but max3 would have no way of knowing where to go back to. This program calls max3 twice, and each call pushes a different return address, so the same ret goes back to a different place each time.

The label _start is not a function in this sense. Nothing called it, so there is no return address on the stack when the program begins. That is why it finishes with the exit system call and not with ret.
