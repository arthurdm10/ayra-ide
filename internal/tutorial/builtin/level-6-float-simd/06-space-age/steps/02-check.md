Press Run (Ctrl+F5) and type a planet and a number of seconds, for example 2 1000000000. On Earth that is 3169. When it works, press Run Tests.

```text
3100 for the example
  divided as integers

3171 for the example
  a year of 365 days, not 365.25

only over_32_bits fails
  converted esi, not rsi

only planet_below_zero fails
  jg where ja is needed

most planets are wrong
  the table has 8-byte items
```
