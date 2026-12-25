This program counts from 10 down to 0 and then exits with status 0. The loop in the middle is three lines:

```asm gas
again:
    dec rcx    # one trip fewer
    jnz again  # again if not 0
```

```asm nasm
again:
    dec rcx    ; one trip fewer
    jnz again  ; again if not 0
```

The processor has no instruction that means "repeat this block". You build a loop from a label and a conditional jump that goes backwards. Everything between the two is the loop body, and one pass through it is called a trip or an iteration.

The instruction dec subtracts 1 from a register and sets the zero flag when the result is zero. The jump jnz means "jump if not zero", and it is another name for jne. It reads the flags that dec just set, so no cmp is needed. While rcx is above zero the jump goes back to again. When dec brings rcx to zero, the jump is not taken and the processor moves on to the next line.

In C, the same loop looks like this:

```c
long counter = 10;
do {
    counter--;
} while (counter != 0);
```

The counter must have a value before the loop starts. If you leave out mov rcx, 10, the loop runs as many times as whatever rcx happened to hold.

The register rax is set to 0 and never changes after that, which is why the status is 0. Near the end of this lesson you will make the loop add up its counter in rax. Before that, you will watch the loop run.
