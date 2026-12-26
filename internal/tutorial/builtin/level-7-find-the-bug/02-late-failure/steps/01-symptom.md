The program in main.s counts the visitors in a museum. It reads how many door events there have been today, and prints the most visitors that were inside at once. An event is some people coming in or going out.

Press Run Tests. Short days give the right number. Some long days give a wrong one. The program does not crash or hang, so no signal tells you where to look.

A loop that goes wrong only after many trips is slow to step through. In this lesson you use two tools for it: the Trace Table, which records values at every trip, and a conditional breakpoint, which pauses only when something you describe is true.

Read the program first. r12 numbers the events from 0, r13 holds the visitors inside now, and r14 holds the most seen so far.
