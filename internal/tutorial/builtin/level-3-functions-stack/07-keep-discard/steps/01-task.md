Two functions go through a list of numbers with a test. keep leaves the numbers that pass, and discard leaves the ones that do not.

```text
list      1 2 3
test      is it even?
keep      2
discard   1 3
```

The test is a function too. Its address arrives as an argument, and you call it with the address in a register:

```asm
    mov rdi, 2
    call r13
```

Write both functions in main.s. The address of the list is in rdi, how many numbers it has in rsi, and the address of the test in rdx. Each number has 8 bytes. Move the numbers that stay to the front of the list, in the same order, and return how many there are.

You can write into the list while you read it, because the place you write to is never ahead of the place you read from.

The test gets a number in rdi and returns 1 or 0 in rax. All four tests change every other register that a function may change, so plan where your values live before you write the loop.

The input has the test (0 always, 1 never, 2 even, 3 odd), how many numbers follow, and the numbers. The first line printed is the list from keep and the second the one from discard.
