The call for input is read, number 0. Its arguments are the mirror image of write:

```text
rax  0, the number of read
rdi  where from: 0 is the input
rsi  address to put the bytes
rdx  how many bytes at most
```

A piece of memory that receives data like this is called a buffer. The number in rdx protects it. Linux never stores more bytes than that, so it must not be larger than the buffer.

The result in rax is the number of bytes you received, and it is often less than you asked for. In a terminal, or in the Console of the IDE, read waits until someone presses Enter and then returns that line, with the newline as its last byte.

read does not put a zero after the text. If you want a string that ends with one, you store it yourself. The usual place is on top of the newline.
