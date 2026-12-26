Two things are worth seeing once before you move on. Neither one is checked.

Set the status to 300 and press Run. The console reports 44. Only the lowest eight bits of the status reach the program that started yours, so the usable range is 0 to 255, and 300 is 256 + 44.

{{gas:Then delete the three instructions under _start, so the program has no exit call,}}{{nasm:Then put 42 back, delete the line with syscall, so the program never asks the kernel to end it,}} and press Run again. A processor does not stop when it reaches the end of your code. It keeps going into whatever bytes come next in memory and treats them as instructions, and very soon one of them touches memory the program does not own. The kernel kills the program for it, which is called a segmentation fault. Run shows this as an exit code of -1, because the program never got to report a status.

That is why every program in this track ends with an exit call. Put the {{gas:three lines}}{{nasm:line}} back before you go on, or use Reset Lesson.

What you learned: the assembler turns your directives, labels and instructions into an object file, and the linker makes a program from it. A program has to end by asking the kernel, with the exit call number 60 in rax and the status in rdi.
