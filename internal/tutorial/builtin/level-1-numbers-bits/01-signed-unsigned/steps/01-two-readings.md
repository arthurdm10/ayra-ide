A byte is eight bits, so it has 256 possible patterns. You can use them to count from 0 to 255, or you can give half of them to negative numbers and count from -128 to 127. The first reading is called unsigned and the second is signed.

```text
bits        hex    unsigned   signed
00000000    0x00          0        0
01100100    0x64        100      100
01111111    0x7f        127      127
10000000    0x80        128     -128
11001000    0xc8        200      -56
11111111    0xff        255       -1
```

The two columns agree until the top bit is 1. From there on, the signed value is the unsigned one minus 256. So 200 and -56 are the same byte, and mov al, 200 and mov al, -56 assemble to the same machine code.

Larger registers work the same way with larger limits. In 32 bits, an unsigned number goes up to 4294967295 and a signed one stops at 2147483647.

In C, the type of a variable says which reading is meant. Assembly has no types. You make the choice each time you pick an instruction, and most of the time that means picking a jump.
