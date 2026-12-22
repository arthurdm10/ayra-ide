The stack is a region of memory that the kernel sets up before your program starts. Programs use it for values they need to put aside for a short time. The register rsp holds the address of the most recent value, which is called the top of the stack.

You should be paused on the first of these lines:

```asm
    mov rbx, rsp
    push 7
    push 9
```

The stack grows toward lower addresses. A push first moves rsp down to make room for one 8-byte value, then stores the value at the new rsp. The operand can be a register, a memory operand or a constant, as it is here.

The number in rsp is some large address that means little by itself, so the program copies it to rbx first. After that, rbx minus rsp tells you how far the stack has grown. Step over the mov, answer the prediction on the push 7 line, and step again.

Look at the Stack panel when you do. It lists the 8-byte slots from rsp upward, so a pushed value appears as a new first row and the older ones move down. Now step over push 9 as well. The stack looks like this, with the lowest address first:

```text
rsp ->   9
         7
rbx ->   what was on top before
```

Don't confuse rsp with [rsp]. The first is an address, and the second is the 8 bytes stored there. You can read the top without removing it with mov rax, [rsp].
