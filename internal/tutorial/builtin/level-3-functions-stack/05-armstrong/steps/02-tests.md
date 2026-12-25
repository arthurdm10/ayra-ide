Press Run Tests. The numbers are 0, 5, 10, 100, 153, 9474, 9475, 9926314 and 9926315. Four of them pass before you write anything, because the answer is 0.

If only 0 fails, your function counts no digits for it. 0 has one digit, so count first and check afterwards. If 153 passes and 9474 does not, look at the exponent: it has to be the number of digits, not 3.

If 5 passes and everything longer that should give 1 gives 0, a value was lost in a call of power. A sum in rcx or rdx is a likely one.

When the first number on the line is not the one you typed, r12 was changed and not put back. Step over the call of armstrong with F10 and the IDE lists the registers that changed.

You may also see a warning that the stack is not 16-byte aligned at the call of power. power does not need that. C functions do.
