A rotational cipher replaces each letter with one further along the alphabet. The key says how far. After z it starts again at a:

```text
key 13
abcdefghijklmnopqrstuvwxyz
nopqrstuvwxyzabcdefghijklm

key 5
OMG -> TRL
```

Capitals stay capitals. Spaces, digits and punctuation are not changed.

The first line of the input is the key, from 0 to 26. GET_DEC puts it in rbx, and it reads the newline after the number too. Everything that follows is the text. Print it with its letters shifted.

The text can have any length and several lines, and the buffer has 64 bytes. Read a piece, change it where it is, write it, and go on until the input ends.
