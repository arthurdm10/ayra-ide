Press Run Tests. There are 21 lines, and the name of each test says what is in it. Thirteen of them pass before you write anything, because their answer is 0.

If tests fail with "killed by a signal", ret did not find the return address. This happens in the lines where something is still open or closed wrongly, when the function returns with brackets left on the stack. Restore rsp first.

```text
unpaired_brackets gives 1
  no check at the end

wrong_closing_bracket gives 1
  popped but not compared

closed_before_opened gives 1
  popped with nothing open
```

If every line that should give 1 gives 0, look at what you push. After a ( the comparison has to be with a ), and those are different characters.

The empty line has no brackets, so nothing is wrong with it and the answer is 1.
