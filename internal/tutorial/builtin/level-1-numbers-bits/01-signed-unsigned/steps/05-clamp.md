The other three lines are temperatures from a sensor that is only accurate between -40 and 125 degrees. The function clamp is supposed to keep a reading inside those limits, but for now it returns whatever it was given. Write the rest of it:

```c
long clamp(long t) {
    if (t < -40) {
        t = -40;
    }
    if (t > 125) {
        t = 125;
    }
    return t;
}
```

Each if becomes a compare, a jump over the body, and a mov. The jump tests the opposite of the C condition, as in the First steps lesson on branches. You need a new label for each place you jump to, and the names must not be used anywhere else in the file.

These numbers can be negative, so think about which family of jumps they need. If the 21 comes out as -40 or 125, you have used an unsigned one.

When all four lines are right, the output is:

```text
3000000000
-40
21
125
```

Press Run Tests to check it.

What you learned: a register holds bits, and your choice of jump decides whether they are read as signed or unsigned. CF reports that an unsigned result did not fit, and OF reports the same for a signed one.
