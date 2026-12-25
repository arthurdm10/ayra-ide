An array is a row of items of the same size with nothing between them. The label gives you the address of the first one, and every other address follows from the size of an item. Here are the four integers of explore.s, 4 bytes each:

```text
item        value  address
numbers[0]  5      numbers
numbers[1]  10     numbers + 4
numbers[2]  15     numbers + 8
numbers[3]  20     numbers + 12
```

C does this arithmetic for you. In numbers[2] the compiler sees an array of int and multiplies the 2 by 4. In assembly you do it yourself, and nothing checks that you used the right size.

There are two usual ways to go through an array. You can keep the start in one register and count 0, 1, 2 in another, which is called an index. Or you can keep a single address, a pointer, and add the item size to it each time.

An index suits code that also needs the position, or that jumps around in the array. A pointer needs one register less and is common when you go from one end to the other.

{{gas:The .int directive stores 4-byte integers, the same size as int in C. The .quad}}{{nasm:The directive dd stores 4-byte integers, the same size as int in C. The dq}} you used before stores 8 bytes, like long.
