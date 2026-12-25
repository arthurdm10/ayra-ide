There are two ways to write x86 assembly. So far you have used Intel syntax. GCC, objdump and many examples on the web use AT&T syntax, unless you ask for something else. The instructions are the same, and so is the machine code.

```text
Intel         AT&T
mov rax, rbx  movq %rbx, %rax
mov ecx, 5    movl $5, %ecx
sub eax, ecx  subl %ecx, %eax
```

There are four differences to remember:

The order is reversed. The source comes first and the destination last. subl %ecx, %eax still computes eax - ecx and puts the result in eax.

Registers start with %.

Plain numbers start with $. Without it, a number is an address.

The last letter of the instruction often tells the size: b is 1 byte, w is 2, l is 4 and q is 8.
