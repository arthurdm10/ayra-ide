There are two notations for x86 assembly. This track writes Intel syntax. GDB and gcc -S print the other one, AT&T, unless you ask them not to, so you will meet it as soon as you look at compiler output.

```text
Intel    cmp rax, rbx
         jl signed_less

AT&T     cmp %rbx, %rax
         jl signed_less
```

Both pairs are the same machine code, and both jump when rax < rbx. AT&T writes % before a register and $ before a constant, and it puts the operands in the opposite order. For a mov, that means the destination comes last: mov $60, %rax puts 60 in rax.

The reversed order causes the most trouble with cmp. Take this pair:

```text
cmp %rbx, %rax
jg  somewhere
```

Read left to right it seems to say "jump if rbx > rax", which is backwards. It jumps when rax > rbx. In AT&T, start from the second operand: compare rax to rbx, then jump if greater. The jump names are the same in both notations, so only the operands need turning around.

To see this on your own program, start debugging explore.s and press Ctrl+Alt+D to open the Disassembly tab. Switch it between Intel and AT&T and watch the cmp lines. Nothing in the program changes, only the way it is printed. This step is not checked.
