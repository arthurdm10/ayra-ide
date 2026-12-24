From here on you get a task and a set of tests, and write a whole function yourself. The first one is the rule for leap years.

A year is a leap year when 4 divides it. Years that end a century are different: 100 divides 1900, so it was not a leap year, even though 4 divides it too. There is one more exception. When 400 divides the year, it is a leap year after all, which is why 2000 had a 29 February.

```text
1997    0    4 does not divide it
1996    1    4 divides it
1900    0    100 divides it, 400 does not
2000    1    400 divides it
```

Write leap_year in main.s. The year arrives in rdi. Return 1 in rax for a leap year and 0 for any other. The code above it reads the year, calls your function and prints rax, so you can leave it alone.

You need a remainder for each question you ask about the year. For 100 and 400 that means a div, and for 4 you can also use a mask.
