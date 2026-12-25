In a terminal you can put words after the name of a program:

```sh
./main 12 -7 30
```

These are its arguments. Linux puts them on the stack before the first instruction runs:

```text
[rsp]       how many: argc
[rsp + 8]   address of argv[0]
[rsp + 16]  address of argv[1]
...
            0 after the last one
```

argc and argv are the names C uses. argv[0] is by convention the name the program was started with, so the first word after it is argv[1], and argc counts the name too.

Each entry is the address of a string that ends with a zero. There are no numbers here, only text: the argument 12 is the two characters '1' and '2'.

This only holds at _start. A push or a call moves rsp, so read argc and the address of the list first. In a program that starts at main, the C library has already done this, and main gets argc in rdi and argv in rsi.
