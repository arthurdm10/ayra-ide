Reading hundreds of rows by eye is work the debugger can do. The most seen so far can never be smaller than the number inside right now. So ask the debugger to pause the first time that is not so.

Click the line tagged @tally and press Alt+F9, or hold Ctrl and click the breakpoint gutter beside it. In the box that opens, type this in Condition and click Save:

```text
$r13 > $r14
```

The condition is a GDB expression, so a register is written with $ in front. The program pauses at this line only when the expression is true.

Press F5 to start. The program pauses on its first instruction, so press F5 again. Type 200 in the Console and press Enter. The debugger stops at the first event that breaks the rule.

Write down r12 in decimal, as the Trace tab shows it when set to DEC. It is the number of the event where things went wrong.
