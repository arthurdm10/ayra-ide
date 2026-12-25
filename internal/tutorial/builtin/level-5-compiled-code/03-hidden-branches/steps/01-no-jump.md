Compilers like to avoid conditional jumps, because a processor loses time when it guesses a jump wrong. For a small if there is another way:

```c
if (value > limit)
    return limit;
return value;
```

```asm
cmp rdi, rsi
mov rax, rsi
cmovle rax, rdi
ret
```

cmov is a mov that happens only if the condition holds. The letters after it are the same as in a jump, so cmovle moves when jle would jump. Otherwise rax keeps its value.

Read it as "rax is the limit, but if value <= limit, rax is the value". The mov between cmp and cmovle does no harm, because mov does not change the flags.
