A **watchpoint** stops the program when a piece of memory is written, whichever instruction does it. The processor does the watching itself, so the program runs at its normal speed. The piece of memory to watch here is `total`, the number that comes out wrong.

1. Press **Debug** (`F5`). The program pauses on its first instruction.
2. Open the **Watch** tab. Type `total` in the field, choose **8B** and **W** (write), then press **Add**.
3. Press **Continue** (`F5`). The program waits for input.
4. Type `111111112` in the **Program Input** row and press `Enter`.

Now press **Continue** again and again. At every stop, note two things: `rcx` in the registers, which is the number of the sale, counted from 0, and the highlighted line.

The program's own additions change `total` too, so expect a stop for each of them before anything strange happens: there are 8 normal stops.

The stop comes **after** the write. The highlighted line has not run yet, and the instruction that wrote `total` is the one that ran just before it. Most stops look alike. Find the one that does not.

To see the value, type `total` in the address field of the **Memory** tab and press `Enter`. The first byte is enough for small numbers.

A watchpoint only stops when the value really changes, and it is gone when the session ends. Add it again if you start over.
