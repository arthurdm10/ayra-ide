Now go back to main.s. It should work out 3 + 4, put the answer in a line of text, and print the line. In C, the first part is:

```c
char msg[] = "3 + 4 = ?\n";
long sum = 3 + 4;
msg[8] = sum + 48;
```

The 48 turns a number into a character. Text is stored as character codes, where the digit 0 has code 48, 1 has 49, and so on up to 9. Adding 48 to 7 gives 55, the code of the character 7. The question mark is at offset 8, counting from 0.

Press Run (Ctrl+F5). The program dies with exit code -1 and prints nothing. To find out where, make sure main.s is the active tab and press F5 twice, once to start the debugger and once to continue. It stops on the instruction that failed, and the IDE describes the bad address and the kind of memory it is in.

The kernel gives memory permissions in blocks called pages, usually 4096 bytes each. Each section ends up in pages that allow what the section is for. When an instruction breaks those permissions, the processor refuses to carry it out and the kernel stops the program with a segmentation fault. The address itself is fine here, and reading from it would have worked. A write to .text fails in the same way.

Compare the failing instruction with the place where msg is defined, and decide what has to move. Only one line needs to change.

Then debug again. Step with F10 until you are past the store, and look at msg in the Memory panel. The byte at offset 8 should now read 37. The Memory panel shows bytes in hexadecimal, and 37 in hexadecimal is 55.
