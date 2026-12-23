Registers hold a few numbers. Text, tables and anything larger go in memory, and a program is divided into sections according to how each part of that memory will be used. The code you have written so far was all in .text. There are three common sections for data.

```text
.text     instructions               read and execute
.rodata   constants                  read only
.data     data with a start value    read and write
.bss      data that starts as zero   read and write
```

The .bss section takes no room in the program file. The file only records its size, and the memory is filled with zeros when the program is loaded.

Inside a section, directives put bytes into memory one after another:

```asm
    .quad 10, 20          # two integers of 8 bytes each
    .byte 1, 2, 3         # three integers of 1 byte each
    .ascii "Hi\n"         # the 3 bytes of the text, nothing more
    .asciz "Hi\n"         # the same text, then a zero byte
    .space 64             # 64 zero bytes
```

C strings end with a zero byte, which is what .asciz is for. This lesson passes lengths around instead, so .ascii is enough.

Open explore.s from the Files tab, then come back to the Learn tab: two labels are now marked in the editor. Its data section would look like this in C:

```c
long numbers[4] = {10, 20, 30, 40};
long value = 0x1234;
```

The names numbers and value are labels, the same kind of thing as _start. A label is the address of whatever comes right after it. It records no type and no size, so the assembler will not stop you from reading past the end of numbers or treating value as text.
