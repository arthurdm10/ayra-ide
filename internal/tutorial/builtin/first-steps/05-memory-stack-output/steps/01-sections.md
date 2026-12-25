Registers hold a few numbers. Text, tables and anything larger go in memory, and a program is divided into sections according to how each part of that memory will be used. The code you have written so far was all in .text. There are three common sections for data.

```text
.text    code       read and run
.rodata  constants  read
.data    variables  read, write
.bss     variables  read, write
```

Variables that begin with a value go in .data, and the ones that begin as zero go in .bss. The .bss section takes no room in the program file. The file only records its size, and the memory is filled with zeros when the program is loaded.

Inside a section, directives put bytes into memory one after another:

```asm gas
.quad 10, 20   # 8 bytes each
.byte 1, 2, 3  # 1 byte each
.ascii "Hi\n"  # 3 bytes
.asciz "Hi\n"  # 3 and a zero
.space 64      # 64 zero bytes
```

```asm nasm
dq 10, 20      ; 8 bytes each
db 1, 2, 3     ; 1 byte each
db "Hi", 10    ; 3 bytes
db "Hi", 10, 0 ; 3 and a zero
times 64 db 0  ; 64 zero bytes
```

{{gas:C strings end with a zero byte, which is what .asciz is for. This lesson passes lengths around instead, so .ascii is enough.}}{{nasm:The 10 is the code of a newline. C strings end with a zero byte, which is why one of the texts has a 0 after it. This lesson passes lengths around instead, so it needs no zero.

In .bss there are no values to write down. resb 64 reserves 64 bytes there.}}

Open explore.s from the Files tab, then come back to the Learn tab: two labels are now marked in the editor. Its data section would look like this in C:

```c
long numbers[4] =
    {10, 20, 30, 40};
long value = 0x1234;
```

The names numbers and value are labels, the same kind of thing as _start. A label is the address of whatever comes right after it. It records no type and no size, so the assembler will not stop you from reading past the end of numbers or treating value as text.
