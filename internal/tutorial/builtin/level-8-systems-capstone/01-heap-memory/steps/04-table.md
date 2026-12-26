main.s reads a number and follows it down to 1: halve an even number, and multiply an odd one by 3 and add 1. Nobody can say in advance how many numbers that takes, so they go in a list. When the list is complete, its length is known, and main asks get_memory for a table of that size. The table gets the total after each number.

End the debugger with Stop (Shift+F5) if explore.s is still paused. Then go back to main.s and press Run (Ctrl+F5). Type 1 in the input line of the Console and press Enter. The program prints "no totals", because get_memory always returns 0. Write it, and give_back too:

```c
void *get_memory(long bytes) {
    long r = mmap(0, bytes, 3,
                  0x22, -1, 0);
    if (r < 0)
        return 0;
    return (void *)r;
}

void give_back(void *address,
               long bytes) {
    munmap(address, bytes);
}
```

mmap and munmap stand for the system calls here, as in explore.s. get_memory answers like malloc: 0 means that there is no memory. The number of bytes arrives in rdi, so move it to rsi before you put 0 in rdi. For give_back both arguments are already in the right registers.

Make main.s the active tab, set a breakpoint with F9 on the line tagged @table, press F5 twice and type 1 again. When the debugger stops, rax should hold an address that ends in three zeros. If it is 0, set a breakpoint on the line after the syscall in get_memory and look at rax there:

```text
-9   EBADF: flag 0x20 missing
-22  EINVAL: flag 0x02 missing
```

If the flags went into rcx, r10 holds whatever was left there, and the result can be anything.

Press Stop and then Run once more. For 1 the output is:

```text
1 1
memory returned: yes
```

A no in the last line means that the table can still be used after give_back. If the program dies with SIGSEGV on the line tagged @store-total, check that rdx was 3.

Run it again and type 0. That list is empty, mmap refuses 0 bytes, and the program should print "no totals". A crash means that the error went back to main as if it were an address.
