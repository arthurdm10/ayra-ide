Press Run Tests. The six lines are robot, Ramen, I'm hungry!, racecar, drawer and an empty one. Two of them pass before you write anything: racecar reads the same both ways, and an empty line has nothing to reverse.

For robot, compare what comes after reversed= with these:

```text
tobor  correct
robot  every pair swapped twice
tobot  stored before both loads
(none) the zero was swapped too
```

Going through the whole string instead of half of it swaps every pair a second time and puts it back. In the last row the zero moved to the front, and printing stops there.

If only drawer and the empty line crash, look at how the loop ends. With an even number of characters the pointers never land on the same one. They pass each other, and a loop that stops with je runs on until it leaves the program's memory. Compare them with jae.

If only the empty line fails and prints reversed without the = sign, your loop swaps before it checks. The last character of an empty string would be one byte before the text, and that byte belongs to reversed=.

To follow the loop, put a breakpoint on its first line, press F5 twice and type robot in the input row under the Console.
