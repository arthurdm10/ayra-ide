Press Run Tests. The inputs are 1, 12, 16, 1000000, 0 and -15.

Starting from 1 takes 0 steps, so the loop has to check for 1 before it does anything. If you get 3 there, it went around once first: 1, 4, 2, 1.

The two inputs below 1 must be caught before the loop. Half of 0 is 0, so a loop that starts there never ends, and the IDE stops the program after about five seconds. With -15 the result depends on your shift. sar keeps the sign, and the numbers end up going around between -1 and -2. shr puts a 0 in the sign bit, which turns -44 into a huge positive number, and after a long detour the program prints 451.

You also get 451 if you check with jb. It reads -15 as unsigned, so nothing looks smaller than 1 except 0. The comparison has to be a signed one.

For a wrong count, debug with 12 and compare rdi with the row of numbers on the last page. A breakpoint at the top of the loop and F5 will take you from one number to the next.
