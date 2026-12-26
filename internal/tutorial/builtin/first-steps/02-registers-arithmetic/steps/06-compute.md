Now write some arithmetic of your own. Go back to main.s, which loads three numbers and then exits with status 0. Make it exit with this instead:

```c
long a = 6, b = 4, c = 5;
exit((a + b) * c);
```

The new instruction you need is imul, which multiplies signed integers. With two operands it works like add: the destination is multiplied by the second operand and the product replaces it.

```asm
    imul rax, rcx
```

The product of two 64-bit numbers can need 128 bits. This form keeps the low 64, which is plenty here. There is also a form of imul with one operand, and an unsigned multiply called mul, but both put part of the product in rdx, and you don't need them for this.

Assembly has no parentheses. The order of the operations is the order of your lines, so the addition has to be finished before you multiply.

Then get the result to the exit call. The status goes in rdi, and the line that puts 60 in rax wipes out anything you had there, so copy your result out before that line runs.

Press Run Tests to check the status. If it is wrong, make main.s the active tab, press F5, and step through with F10. Say to yourself what each line should do to rax, and look for the first one that does something else.

To see what one line did, such as your imul, put the cursor on it and press Ctrl+Enter, which is Run Through This Line. It builds and starts the program afresh, runs as far as that line, runs it and pauses, so the Registers panel shows its effect. A breakpoint on an earlier line stops it there instead.

What you learned: mov copies a value, while add and sub also read their destination before changing it. A write to al changes one byte, a write to eax also clears the upper half of rax, and a result that does not fit its register wraps around.
