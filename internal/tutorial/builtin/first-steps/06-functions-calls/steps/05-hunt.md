With max3 working, press Run. The status is still 80. The total should have grown by 91 and 64, and it is as if those two rounds never happened.

You know max3 returns the right values, so look at what happens to the total afterwards. Set a breakpoint on the line tagged @call-max2, start the debugger and continue until you get there. Before you go on, check rbx. It holds 155, which is 91 + 64, so nothing is lost yet.

Answer the prompt, then press F10 to run the whole call as one step.

Look at both registers now. The result in rax is 40, and that is correct: 40 is larger than 17. If you tested max2 by its return value alone, you would call it finished. The damage is in rbx, which belongs to the caller.

The IDE checks this rule when you step over a call. It compares the callee-saved registers before and after, and warns you in the Registers panel. The warning is in hex, where 155 is 0x9b and 40 is 0x28:

```text
callee-saved rbx changed across "call ..." at 0x...: 0x9b -> 0x28
```

Now read max2 and find the instruction that overwrites rbx. The next line of _start adds rax to rbx, 40 + 40, and there is your 80.
