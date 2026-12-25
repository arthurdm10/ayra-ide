Press Run Tests. There are eight inputs, and their names say what is special about them. You can also press Run and type a name in the Console within five seconds.

```text
Alice, then a new line
  the newline was printed too

One for , one for me.
  empty line not recognised

One for Zo, one for me.
  last byte always removed
```

The last one is the test no_newline. A file does not have to end with a newline, so look at the last byte before you remove it.

In empty_input there is nothing to read at all, not even a newline, and read returns 0. The answer is the same as for an empty line.
