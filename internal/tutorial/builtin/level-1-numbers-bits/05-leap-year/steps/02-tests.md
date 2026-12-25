Press Run Tests. There are nine years to get right, and each test has the year in its name. Five of them pass before you write anything, because the starter answers 0 every time.

If one fails, try that year in the debugger. Set a breakpoint with F9 on the first line of leap_year and press F5 twice. The program now waits for a number, so type the year in the input row under the Console and press Enter. The debugger stops at your breakpoint with the year in rdi.

Run (Ctrl+F5) reads the input row too. The program waits there until you type a year and press Enter. Stop (Shift+F5) ends it without one.

The centuries are the usual trouble. If 1900 gives 1, the program answers as soon as it sees that 4 divides the year. If 2000 gives 0, it stops at 100 and never gets to 400. And if every answer is wrong in a way that makes no sense, look at rdx just before each div.
