Click Open explore.s above (or switch to its tab) and keep explore.s as the active tab. The text there is eight times the letter A, and the buffer has 8 bytes.

Set a breakpoint with F9 on the line tagged @copy and another on the line tagged @copied. Press F5 until you are on @copy, and open the Stack tab. The first row is the buffer, and the second is the price, 0x12C, which is 300. The third is the caller's rbp, 0 here, and the fourth is the return address.

Answer the question, then press F5 to run the whole loop.

The first row is now full of 0x41, the code of A. Look at the second row too. Nothing has crashed, and the program ends as if all were well. Only the price is wrong.

To see it happen, start again, put a breakpoint on the line tagged @store and press F5 once for each byte.
