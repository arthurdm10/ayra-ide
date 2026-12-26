A C function returns one value, but that value can be a struct:

```c
struct pair {
    long first;
    long second;
};
```

This one is 16 bytes long. The first 8 come back in rax and the other 8 in rdx. A larger struct does not fit. For that the caller passes an address in rdi, which moves the other arguments one register along. The function stores the result there and returns the address in rax. All of this is about whole numbers and addresses. Two doubles would come back in xmm0 and xmm1.

totals returns such a pair. Its code shows which numbers are added for each half.

If the program is still paused, end it with Stop (Shift+F5). Keep explore.s as the active tab, set a breakpoint with F9 on the line tagged @return, and press F5 until you stop there. Answer the first question.

The second one is about alignment. rsp has to be a multiple of 16 just before a call, and arguments on the stack count. Two of them make 16 bytes and change nothing. One makes 8, so the caller takes 8 more:

```asm
    sub rsp, 8
    push 7
    call totals
    add rsp, 16
```

The sub comes first. The function looks for its seventh argument right next to the return address, and with the sub after the push there would be a gap. The add gives back both, the argument and the 8 unused bytes.

Press F10 until the sub tagged @pad. rsp is a multiple of 16 there. Answer the second question, which is about the sub alone.
