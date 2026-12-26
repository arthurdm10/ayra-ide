Now the total. This time there is no warning to start from, so step through the program and let the ABI checker watch it.

While you step, the IDE compares the registers before each call with the registers after it. If a function returns and has changed one that it must leave alone, a box titled ABI violation appears above the registers. It names the call and the register, with the old value and the new one. The Console keeps the same message in a line that starts with [abi]. ABI is short for application binary interface, the agreement about calls from "Keeping values across a call".

Press F5 to start. Then press F10 until you reach the line tagged @row. On the first F10 the program waits for its input: type 312 in the input line of the Console and press Enter. Use only F10 and F11 here, because F5 pauses these checks.

Press F10 once more to run the whole call, and read the message.

That call runs other functions, so find out which one is to blame. Keep pressing F10 until you are on @row for the second match. This time press F11 to go into print_row, and F10 to run each call in it as a whole. The message appears right after the call that did it.

The Stack tab helps you see why. Just after F11 has taken you into a function, the top row is the address to return to. Each push then puts the old value of a register on top of it. A function that wants to use a register it must leave alone has to put the old value there first and take it back before its ret. Go into each function with F11 and compare what it changes with what it has saved.
