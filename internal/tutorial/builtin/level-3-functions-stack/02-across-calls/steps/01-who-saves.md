First Steps had a table of the registers a function may change and the ones it has to leave alone. There it was about the function being called: max2 broke the rule and lost its caller's rbx. This lesson looks at the same rule from the side of the caller.

```text
may change:
  rax rcx rdx rsi rdi r8 to r11
must stay the same:
  rbx rbp rsp r12 to r15
```

Any call can overwrite the first group. If you need a value from it afterwards, there are two ways to keep it.

One is to push it before the call and pop it after. That works well for one value and one call.

In a loop, use a register from the second group. The function you call has to leave it alone, so it is safe there on every pass. You have a caller too, and the register is not yours, so push it at the start of your function and pop it before the ret. That is two instructions for the whole loop.
