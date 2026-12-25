Because of these small differences, programs rarely use je with doubles. They check whether two numbers are close enough, or they only ask which one is larger.

Go back to main.s. larger should return the larger of two doubles. The program calls it with 2.5 and 4.0, and then with 4.0 and 2.5. It prints the results in tenths, so you should see 40 twice.

Press Run (Ctrl+F5). It prints 25 and 40, and then waits for the numbers of the next step. Press Stop (Shift+F5).

larger uses jg, which is for signed integers. jg jumps when ZF is 0 and SF equals OF. After comisd, SF and OF are both 0, so jg jumps for every pair that is not equal.

Change the jump. Then set a breakpoint with F9 on the line tagged @first and debug again. rbx should be 40.
