Press Run Tests. The numbers are 0, 5, 10, 100, 153, 9474, 9475, 9926314 and 9926315. Four of them pass before you write anything, because the answer is 0.

If only 0 fails, your function counts no digits for it. 0 has one digit, so count first and check afterwards. If 153 passes and 9474 does not, look at the exponent: it has to be the number of digits, not 3.

If 5 passes and everything longer that should give 1 gives 0, a value was lost in a call of power. A sum in rcx or rdx is a likely one.

When the first number on the line is not the one you typed, r12 was changed and not put back. Step over the call of armstrong with F10 and the IDE lists the registers that changed.

If you step into armstrong with F11 and then over the call of power with F10, you may see a warning that the stack was not 16-byte aligned at the call of power. armstrong starts with rsp 8 off, because the call that got you there pushed 8 bytes. An odd number of pushes puts it right. With an even number, put sub rsp, 8 after the pushes and add rsp, 8 before the pops. power would work either way, but some C functions crash on a misaligned stack, so make it a habit. "Calling C" gives the full rule.
