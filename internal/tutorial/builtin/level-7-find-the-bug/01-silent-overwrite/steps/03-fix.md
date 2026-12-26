You have seen which instruction changed `total` when it should not have. Now ask why it ran at all, with that value in `rcx`.

Change as little as you can in `main.s`, then press **Run Tests**. Every case has to pass, including the lines with exactly 8 digits.

### What you learned

A write through an index that is out of range does not fail: it changes whatever lies next in memory, and the damage shows up somewhere else. A watchpoint on the damaged value stops the program right after the instruction that wrote it, even when that instruction never mentions its name.
