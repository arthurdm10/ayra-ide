A number larger than 255 needs more than one byte, and there are two ways to put those bytes in memory. Take 0x12345678:

```text
offset           +0  +1  +2  +3
little-endian    78  56  34  12
big-endian       12  34  56  78
```

x86-64 is little-endian: the lowest byte goes first, at the lowest address. You saw that in First steps, where 0x1234 was stored as 34 12.

Many file formats and network protocols are big-endian. PNG pictures are one example, and so are the addresses and lengths in an internet packet. If you load such a number with a plain mov, you get its bytes in the wrong order.

The order is only a question of memory. A register has no first byte. It has low bits and high bits, and a load decides which byte in memory goes where.

One instruction converts between the two:

```text
bswap eax    reverse 4 bytes
bswap rax    reverse 8 bytes
```
