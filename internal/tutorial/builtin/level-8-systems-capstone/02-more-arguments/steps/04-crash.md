main.s reads two windows on a screen. Each has four numbers: the x and y of its top left corner, its width and its height. The program should print both sizes and the size of the part that the windows share.

End the debugger with Stop (Shift+F5) if explore.s is still paused. Then go back to main.s and press Run (Ctrl+F5). Type these eight numbers in the input line of the Console and press Enter:

```text
50 20 60 30 -10 -30 90 70
```

The program dies with SIGSEGV. The function report calls printf with seven whole numbers and addresses: the format, the two sizes, and the shared width and height. A percentage goes in xmm0 as well, but that does not use up one of the six registers. The shared height is the seventh, so report pushes it.

Make main.s the active tab, set a breakpoint with F9 on the line tagged @print-call, press F5 twice and type the numbers again. The last hex digit of rsp is 8. As in "Calling C", printf saves the xmm registers with an instruction that needs a multiple of 16.

report starts with a push of rbx, which put rsp right, and the push of the argument put it wrong again. Fix it, and change the line tagged @clean-up to match.

Press Stop and run the program again. The line it prints should end like this:

```text
... share 0 x 0, 0.0%
```

If the second number of the shared size is not 0, printf read the 8 unused bytes, so they are on the wrong side of the argument. They hold whatever was left there, which can also be 0 by chance, so check the order of the two lines in any case. If the program still dies, compare how much report takes from the stack with how much it gives back.
