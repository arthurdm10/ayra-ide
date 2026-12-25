A year is one trip around the sun. Mars needs almost twice as long for it as the Earth, so on Mars you would be about half as old, counted in years.

Write age in main.s. It gets the number of a planet in rdi, from 0 for Mercury to 7 for Neptune, and an age in seconds in rsi. Return the age in years of that planet as a double in xmm0.

An Earth year has 31557600 seconds. The table years says how long a year on each planet is, counted in Earth years:

```text
age in Earth years
  = seconds / 31557600

age on the planet
  = age in Earth years
    / years[planet]
```

If the number is not 0 to 7, there is no such planet. Return -1.0 without reading the table.

The code above your function multiplies the result by 100 and rounds it, so an age of 31.69 years is printed as 3169.
