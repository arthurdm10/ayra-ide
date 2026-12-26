Repair the function you found. There are two good ways: let it work in a register that it is allowed to change, or save the old value first and put it back before the ret.

Changing _start so that it keeps the total somewhere else could hide the problem, but the function would still break its side of the agreement, and the next program that calls it would have the same trouble.

Press Ctrl+Shift+F5 to start again with the new code, and step over the call with F10 as before. No ABI message should appear now. At the next row, go into the call with F11 and step through it with F10. There should be no message there either: a repair in the wrong function can hide the problem from the outside. Then press Run Tests.

What you learned: a value can get lost across a syscall as well as across a call, and the line that shows the wrong result is often far from the one that lost it. The build warning finds the first kind when the lost register is read a little further down, before any label, jump or call, and stepping with F10 and F11 finds the second. When a call is reported, go into it with F11 and step over the calls inside it until only one function is left.
