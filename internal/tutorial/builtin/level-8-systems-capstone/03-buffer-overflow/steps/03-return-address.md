Now a longer text. If explore.s is still paused, end that session first with Stop (Shift+F5), because F5 would only continue it. Then click Open explore_long.s above and keep it as the active tab. The function is the same, but the text has 32 letters: eight A, eight B, eight C and eight D. Their codes are 0x41, 0x42, 0x43 and 0x44.

Set breakpoints with F9 on the lines tagged @copy, @copied, @restore and @return, and press F5 to go from one to the next. Two questions come up on the way. You can type the answers in hexadecimal.

After each answer, look at the four rows of the Stack tab again and find the rows that the copy has changed.

The function gets as far as its last line, because nothing before that needs the return address. At @return, look at the top of the stack. ret takes that value as the address to go to. Press F10, and the program stops with SIGSEGV on the ret, because no program can have code at that address.

The line that crashes is not the line with the mistake. If a program dies on a ret, look at the top of the stack first. What you find there often tells you which data went too far.

Someone who chooses the input can abuse such a mistake to take over a program, which is why C compilers can add a check, called a stack protector, that ends the program before the ret. It does not repair the copy. That is up to the programmer.
