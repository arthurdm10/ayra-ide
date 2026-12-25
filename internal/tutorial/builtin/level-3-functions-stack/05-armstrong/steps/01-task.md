Take the digits of a number, raise each one to the power of how many digits there are, and add up the results. If you get the number itself, it is an Armstrong number.

```text
153   3 digits
      1^3 + 5^3 + 3^3
      1 + 125 + 27 = 153   yes

100   3 digits
      1^3 + 0^3 + 0^3 = 1  no
```

Write armstrong in main.s. The number is in rdi. Return 1 in rax if it is an Armstrong number and 0 if it is not.

The function power is already there. It gets a number in rdi and an exponent in rsi and returns the result in rax. It changes rcx and rdx, so anything you need after the call has to be somewhere else.

The code above reads a number, calls your function, and prints the number and your answer on one line. It keeps the number in r12 during the call.
