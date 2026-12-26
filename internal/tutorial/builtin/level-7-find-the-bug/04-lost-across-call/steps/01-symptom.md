This program reads one line with the goals a team scored in each match, one digit for each match. It prints a row for every match and then the total. For the line 312 it should print this:

```text
### 3
# 1
## 2
total=6
```

Press Run (Ctrl+F5), type 312 in the input line of the Console and press Enter. The program ends without a crash, but the bars do not match the numbers beside them, and the total is wrong too.

Those are two bugs with nothing to do with each other. Look for them one at a time, so that you know which change repaired what.

Try a few more lines, such as 1, 111 and an empty one, and note what is right and what is wrong each time. Then read main.s. It has a loop in _start and a few small functions, and all of them look reasonable.
