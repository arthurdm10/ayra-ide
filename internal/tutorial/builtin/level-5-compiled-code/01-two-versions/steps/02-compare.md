Open explore.s from the Files tab, come back to the Learn tab, and keep explore.s as the active tab.

The -O0 version starts by saving its arguments:

```asm gas
push rbp
mov rbp, rsp
mov QWORD PTR [rbp-24], rdi
mov QWORD PTR [rbp-32], rsi
```

```asm nasm
push rbp
mov rbp, rsp
mov qword [rbp-24], rdi
mov qword [rbp-32], rsi
```

It never lowers rsp to make room. The calling convention promises that the 128 bytes below rsp are left alone, so a function that calls nothing can use them. This area is called the red zone.

Set a breakpoint with F9 on the line tagged @read-hits, and press F5 twice. Answer the first question and press F10.

To multiply by 10, both versions compute 4 times the number plus the number, and double that. sal is another name for shl.

Work out the score for 7 hits and 4 misses. Set a breakpoint on the line tagged @call-O2, press F5, answer the second question and press F10 to run the whole function.
