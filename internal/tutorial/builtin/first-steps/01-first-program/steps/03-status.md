Whatever is in rdi when the exit call runs becomes the program's exit status. That number is the only thing this program tells the outside world. A shell remembers the status of the last program it ran, and echo $? prints it. By convention 0 means success, and every other value means whatever the programmer decides.

This lesson's test checks that number. Change the program so it exits with status 42, then press Run Tests. The test runs your program and compares its status with 42.

A change to the source does nothing until the program is assembled and linked again. Run and Run Tests both do that for you. In a terminal the same steps look like this:

```sh gas
as -o main.o main.s
ld -o main main.o
./main
echo $?
```

```sh nasm
nasm -f elf64 main.asm
ld -o main main.o
./main
echo $?
```

{{gas:The assembler, as, translates your text into machine code and writes it to an object file.}}{{nasm:The assembler, nasm, translates your text into machine code and writes it to an object file, main.o. The option -f elf64 picks the format that Linux uses.}} The linker, ld, turns the object file into a program the kernel can load, and records where _start is.
