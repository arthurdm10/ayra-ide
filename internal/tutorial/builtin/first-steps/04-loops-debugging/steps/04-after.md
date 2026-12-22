If you keep pressing F5, the stops on the dec line show rcx as 10, 9, 8 and so on down to 1. None of them shows 0. The last stop comes before the last dec, while rcx is still 1. Then dec makes it 0, jnz does not jump, and the program leaves the loop without passing your breakpoint again.

To see the zero you need to stop on a line that runs after the loop. The line tagged @done is the first one.

Click the @loop line and press F9 to remove that breakpoint. Click the @done line and press F9 to set a new one. Then press F5. If the program has already ended, F5 starts it again and pauses on the first instruction, so press it once more.

This time the remaining trips all run without a pause, and the debugger stops on @done with rcx at 0. The zero flag is still set as well, because jnz only reads the flags and nothing has changed them since the last dec.

You could also have left the first breakpoint in place and pressed F5 once for every trip, but not every loop makes only ten. If you only need the result of a loop, a breakpoint after it gets you there in one press.
