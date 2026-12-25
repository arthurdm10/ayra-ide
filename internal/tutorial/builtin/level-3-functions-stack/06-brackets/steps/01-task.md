A line of text has round, square and curly brackets in it. Find out whether they match: each opening bracket needs a closing one of the same kind, and they have to be closed in the reverse order.

```text
{[]}   1
([)]   0  wrong order
{}[    0  [ stays open
[]]    0  ] was never opened
(a+b)  1  letters are skipped
```

The bracket that was opened last has to be closed first. That is what a stack does. Push something for every opening bracket and pop it when a closing one arrives.

Write balanced in main.s. It gets the address of the string in rdi, with a zero at the end. Return 1 in rax if everything matches and 0 if it does not.

At the end of the text the stack tells you whether something is still open. The return address is on that same stack, so your function has to put rsp back before it returns, on every path. A frame pointer makes that easy.

read_line below your function reads the text, as it did in "Practice: Reverse a string".
