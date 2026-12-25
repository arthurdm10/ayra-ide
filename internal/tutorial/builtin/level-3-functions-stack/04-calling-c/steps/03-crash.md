Go back to main.s and press Run (Ctrl+F5). It should print the price of a coffee and a list of numbers. It dies with SIGSEGV and prints nothing.

The function print_price calls printf with three arguments:

```text
rdi   "%s %.2f\n"
rsi   "Coffee"
xmm0  2.5
eax   1
```

The format says what to print: %s is a string and %.2f a decimal number with two places. Decimals travel in the xmm registers, a separate set. printf takes any number of arguments, so it cannot know how many came in xmm registers. The caller puts that number in eax.

All four are correct here. Set a breakpoint with F9 on the line tagged @print-call, press F5 until you stop there, and look at the last hex digit of rsp. It is 8.

With a decimal to print, printf saves xmm registers on the stack with an instruction that only works on multiples of 16. A call with a wrong stack can also go well for years, as long as the function has no such instruction in it. The IDE can warn you about it, but only if you walk to the call with F10 and F11. After F5 it no longer checks.

print_price was called by main, so it starts 8 off, like every function. Fix that, and give the room back before the ret.
