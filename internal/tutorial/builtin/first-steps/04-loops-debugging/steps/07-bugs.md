Most broken loops either run one trip too many or too few, or never end. Neither experiment here is checked, so keep a note of your working version.

An off-by-one error usually comes from the condition. This version counts up:

```asm
    mov rcx, 1
    mov rax, 0
again:
    add rax, rcx
    add rcx, 1
    cmp rcx, 10
    jl again
```

It exits with 45, because the loop ends when rcx reaches 10 and the 10 is never added. With jle in place of jl it exits with 55. To check a loop like this, work out the first and last trips by hand.

For a loop that never ends, go back to your own version and move the line mov rcx, 10 to just below the label again. Now every trip sets the counter back to 10, so dec always leaves 9 and jnz always jumps. Press Run, and Shift+F5 to stop it. In the debugger, a breakpoint on the @loop line shows rcx at 10 every time.

A count-down loop that starts at 0 has a similar problem. The first dec wraps rcx round to the largest unsigned 64-bit value, and the loop has an enormous number of trips to go. A system call inside a loop can also spoil the counter, because syscall overwrites rcx and r11.

If you also use GDB in a terminal, these commands match the keys in this lesson:

```text
break *again        set a stop
run                 start
info registers rcx  show rcx
stepi               step into
nexti               step over
continue            run on
```

The breakpoint goes on the first instruction after the label. Without a name, info registers shows all the registers. Both stepi and nexti run one instruction, but nexti runs a called function to its end. After continue, the program runs until the next breakpoint.

What you learned: a loop is a label and a conditional jump back to it, such as dec followed by jnz. Breakpoints and F10 let you watch it run, and working out the first and last trips helps you catch a count that is off by one.
