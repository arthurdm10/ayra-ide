Go back to main.s. It is the till of a small shop. Each order is a line with two numbers, the item and how many of it, and a 0 closes the till. The function sell should do this:

```c
long sell(long number,
          long count)
{
    struct item *it =
        &items[number - 1];
    long cost = it->price;
    cost *= count;
    if (count >= 10)
        cost = cost * 3 / 4;
    if (cost < 20)
        cost += 4;
    takings += cost;
    it->stock -= count;
    return cost;
}
```

Press Run (Ctrl+F5) and type these lines in the Program Input row under the Console, with Enter after each:

```text
2 3
2 12
```

The first order is fine and prints a total of 24. The second should print 72, but the program dies. Run Tests shows the same: five tests pass, and three are killed by a signal.

Now catch the crash with the log on. Keep main.s as the active tab, press F5, click Rec, and press F5 again. The program waits for input, so type the same two lines.

The debugger stops on the line tagged @stock with SIGSEGV, the signal for a memory access that is not allowed. Look at the address in the crash message, and at the registers that the line uses. One of them can't be right.

This line only uses the value. Leave the session open, because you need the log in the next step.
