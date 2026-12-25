Go back to main.s. It should copy what you type to the output. Press Run (Ctrl+F5), type cat in the input line of the Console and press Enter. Run ends a program after five seconds, typing included, so be quick or start it again. You get this:

```text
cat              what you typed
cat              the copy
.......lines: 0  and 60 dots
```

The buffer in this program starts full of dots, so that you can see the mistake. In most programs those bytes would be zeros or the end of an earlier line.

Look at the write call in copy. It always asks for 64 bytes, and only the first four came from you.

read left the right number in rax. Use it for rdx, but mind the order: rax is also where the number of the next system call goes, so take the count out first.

Then set a breakpoint with F9 on the syscall tagged @echo and press F5 until the program waits. Type a word, and when the debugger stops, rdx should be the length of your line, newline included.
