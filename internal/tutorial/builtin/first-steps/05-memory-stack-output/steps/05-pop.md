A pop does the two halves of a push in the opposite order. It loads the 8 bytes at rsp into its operand, then adds 8 to rsp.

```text
push x     rsp = rsp - 8, then store x at [rsp]
pop  r     load r from [rsp], then rsp = rsp + 8
```

You should be paused on pop rax, with 7 and 9 both pushed. Predict what rax will hold and press F10.

The value pushed last comes off first. That matters when you save registers. If you push rax and then rcx, you have to pop rcx and then rax, or the two values trade places.

After the pop, look at the Stack panel. The top of the stack is 7 again, and the second objective checks for that.

The 9 has not been erased. A pop only moves rsp, and the old bytes stay in memory below it until something overwrites them. Treat anything below rsp as gone, because the next push will reuse that space.

Step once more to run pop rcx. It takes the 7, and rsp is back to the address you saved in rbx. Every push now has its pop. If you lose count, the next pop hands you a different value from the one you expected, and nothing warns you. The last lines of explore.s are the exit call, so press F5 to finish.
