The label png marks the first 24 bytes of a PNG picture. Eight bytes identify the format, another eight begin the first block, and then come the width and the height. Each of those two is 4 bytes, highest byte first:

```text
offset 16   00 00 02 80   width
offset 20   00 00 01 e0   height
```

The program passes the address of each to read_big and prints what comes back. In C, the function puts the number together one byte at a time:

```c
unsigned int read_big(
    const unsigned char *p)
{
    return p[0] << 24
         | p[1] << 16
         | p[2] << 8
         | p[3];
}
```

You need only two instructions before the ret. The picture is 640 by 480, so press Run and compare the last two lines with these:

```text
640            correct
480
2147614720     bytes not swapped
3758161920
2748779069440  swapped 8 bytes
2061584302080
```

A C compiler recognizes the function above and often produces the same two instructions. When both numbers are right, press Run Tests.

What you learned: a number in memory is stored lowest byte first, and bswap turns the order around. A record is fields at fixed offsets, with padding where you want a field to start on a multiple of its size.
