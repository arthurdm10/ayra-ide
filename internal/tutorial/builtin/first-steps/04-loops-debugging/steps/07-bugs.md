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

To try it without touching main.s, stop any debugging with Shift+F5, open the Command Palette with Ctrl+Shift+P and run New Scratchpad. Paste the lines where its comment asks for instructions. A scratchpad exits with status 0, so set a breakpoint on its mov rax, 60 line, press F5 twice and read the total in rax.

For a loop that never ends, switch back to main.s and move the line mov rcx, 10 to just below the label again. Now every trip sets the counter back to 10, so dec always leaves 9 and jnz always jumps. Press Run, and Shift+F5 to stop it. In the debugger, a breakpoint on the @loop line shows rcx at 10 every time.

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
