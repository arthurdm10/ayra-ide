Now a longer text. Click Open explore_long.s above and keep it as the active tab. The function is the same, but the text has 32 letters: eight A, eight B, eight C and eight D. Their codes are 0x41, 0x42, 0x43 and 0x44.

Set breakpoints with F9 on the lines tagged @copy, @copied, @restore and @return, and press F5 to go from one to the next. Two questions come up on the way. You can type the answers in hexadecimal.

At @copied the four rows of the Stack tab hold one letter each. The price is gone, and so are the caller's rbp and the return address.

The function still gets quite far. It runs to its last line, because nothing before that needs the return address. At @return, the top of the stack is 0x4444444444444444, and ret takes that as the place to go. No program can have code at that address. Press F10, and the program stops with SIGSEGV on the ret.

The line that crashes is not the line with the mistake. If a program dies on a ret, look at the top of the stack. If you find letters there, look for a copy that went too far.

Someone who chooses the input can abuse such a mistake to take over a program, which is why C compilers can add a check, called a stack protector, that ends the program before the ret. It does not repair the copy. That is up to the programmer.
