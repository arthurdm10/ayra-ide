Text is an array of bytes with a number for each character. The numbers come from a table called ASCII, and three rows of it are worth remembering:

```text
'0' to '9'   48 to 57
'A' to 'Z'   65 to 90
'a' to 'z'   97 to 122
```

A space is 32 and an exclamation mark is 33. In a program you can write 'A' and the assembler puts 65 there. Accented letters and most other symbols take more than one byte in UTF-8, so these lessons stay with plain ASCII.

An address says where a text starts but not where it ends. C solves that by putting one extra byte after the last character, with the value 0. That is the number 0 and not the digit '0', which is 48. A function that gets a string receives only its address and reads until it finds the zero.

{{gas:The assembler has a directive for each kind:}}{{nasm:In NASM you write the zero yourself:}}

```text gas
.ascii "Hi!"  3 bytes
.asciz "Hi!"  4 bytes, zero last
```

```text nasm
db "Hi!"     3 bytes
db "Hi!", 0  4 bytes, zero last
```

The write call of First steps needed a length, {{gas:so .ascii was enough there}}{{nasm:so the text had no zero there}}. PRINT_STRING from {{gas:io64.s}}{{nasm:io64.inc}} looks for the zero, as strlen and printf do in C.
