Open explore.s from the Files tab, come back to the Learn tab, and keep explore.s as the active tab.

The first part divides 57 by 10. It splits the shift by 35 into 32 and 3, so that you can look at the number in between.

0xCCCCCCCD divided by 2 to the power 32 is very close to 0.8. After the shift by 32, rax holds 57 times 0.8, without the fraction. The shift by 3 then divides by 8.

Press F5, then F10 until you are on the line tagged @high-half. Answer and press F10.

The next question is about a signed number. A shift to the right by 3 looks like a division by 8. sar keeps the sign, but it rounds down, to the next lower number. -9 / 8 is -1.125.

Press F10 until you are on the line tagged @shift. Answer and press F10.
