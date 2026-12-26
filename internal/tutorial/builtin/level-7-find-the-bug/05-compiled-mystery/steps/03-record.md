Somebody used the same code to scramble a few messages. main.s turns them back into text, but it does not know the code yet. Until then it prints them as scrambled as they came.

If mystery is still being debugged, press Stop. Then open main.s and write your code between the quotes on the line tagged @code. The rest of the program is finished, and the comment at the top says how it works.

Press Run Tests. There are eight messages, and the names of the tests say how long they are. The first letter of a message needs only the first letter of the code, the second letter needs the second, and so on. So a wrong letter in the code spoils only the messages that are long enough to reach it:

```text
1_letter passes
2_letters passes
4_letters fails
  look at letters 3 and 4
```

If the short messages pass and only the longest fail, check the length of your code as well.

The tests cannot see how you found the code. mystery has the last word: debug it once more without the breakpoint, type the code, and it should answer Open.

What you learned: a program without source or symbols still shows its strings, and the instruction that uses a string leads to the code that matters. Stored data is not always the answer itself, so read what happens to the input before the comparison. To get the input back, undo those operations in reverse order.
