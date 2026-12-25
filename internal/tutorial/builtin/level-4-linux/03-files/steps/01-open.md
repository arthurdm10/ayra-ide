A program cannot read a file by its name. It first asks Linux to open the file and gets a descriptor back, a small number that stands for the open file. read and write take that number in rdi, the same way they take 0 and 1.

```text
rax  2, the number of open
rdi  address of the name
rsi  0 to open it for reading
```

The name is a string with a zero at the end, so {{gas:use .asciz.}}{{nasm:write a 0 after the text.}} A name without a slash is looked up in the folder where the program runs. The IDE runs a lesson in its own folder, where the files of the Files tab are.

Linux hands out the lowest number that is free. If the file cannot be opened, rax holds a negative error.

read continues where the last one stopped, so a loop gets the file piece by piece. When you are done, close gives the descriptor back:

```text
rax  3, the number of close
rdi  the descriptor
```

Linux closes everything when a program ends. A program that runs for days and forgets to close its files will reach a limit, and then open fails.
