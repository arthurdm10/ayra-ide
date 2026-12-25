Put your word in the line tagged @answer and press Run (Ctrl+F5).

If it is rejected, set a breakpoint with F9 on the line tagged @compare and press F5 until the debugger stops there. rdx is your letter after the change and rcx is the letter it should be. Press F5 again for the next letter. The first stop where they differ shows which letter is wrong.

When it is accepted, press Run Tests.

You have now read three functions without seeing their C code. The same steps work on larger programs: find where the inputs go, write down what each block computes, and work back from the comparisons.

The answer is in the solution folder as well, so Show Solution gives it away.
