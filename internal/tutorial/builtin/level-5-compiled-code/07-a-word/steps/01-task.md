The last puzzle takes a text. rdi holds the address of your answer:

```asm gas
answer:
    .asciz "?????"
```

```asm nasm
answer:
    db "?????", 0
```

accepts goes through it in a loop and compares each letter with a letter of key. The two are not equal, because each of your letters is changed first.

Find out what rax counts and what value it has at the xor. The add stands above the xor, so it is one more than you may expect. key[rax-1] makes up for that.

When you know how one letter is changed, you can work out the answer from key. movsx reads one byte and extends it to 8 bytes, as in "Changing size".

You need the codes of the letters. a is 97, b is 98 and so on to z, which is 122. The answer is an English word in small letters.
