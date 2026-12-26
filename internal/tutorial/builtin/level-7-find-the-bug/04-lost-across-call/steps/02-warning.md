Start with the bars. For this one you do not need the debugger, because the IDE has already noticed something.

Every build checks your source for a few common mistakes. The program still builds and runs, so the warning is easy to miss. Press Run again and look in the Console, above the output of the program, for a line with the word warning. Press F8 to jump to the place it is about. The ▲ beside the line numbers marks it too, and shows the message when you point at it.

Read the message and the code around that line, work out how it leads to the bars you saw, and repair it.

Run the program with 312 again. When the bars are right and the warning is gone, this bug is done. The total is still wrong, and no warning mentions it. The check knows only a few mistakes, so a build without warnings can still have bugs.
