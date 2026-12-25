Go back to main.s. gap returns the difference between two neighbours in a list. The original is in the comment above it:

```att
movl 4(%rdi,%rsi,4), %eax
subl (%rdi,%rsi,4), %eax
ret
```

Press Run (Ctrl+F5). The program calls gap with index 1, so it should print 58 - 25, which is 33. It prints 58 and waits for input. Press Stop (Shift+F5) to end it.

One of the two lines was translated, but its operands stayed in AT&T order. In Intel syntax that is also a valid instruction, so the assembler does not complain. It does something else: it subtracts eax from the list in memory. The result is wrong, and the list is damaged as well.

Fix the line. Set a breakpoint with F9 on the line tagged @gap-result and debug again. eax should be 33.
