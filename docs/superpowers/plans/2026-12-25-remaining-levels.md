# Levels 3 to 6: The Remaining Lesson Packs

**Goal:** Ship the last four levels of the Learn tab: functions and the stack, talking to Linux, reading compiled code, and floating point with SIMD. Each has four small lessons and three practice exercises.

**Status:** reviewed 2026-12-25, cleared to start.

**Branches:** one per level, each from the one before: `feat/functions-and-stack`, `feat/talking-to-linux`, `feat/compiled-code`, `feat/floating-point-simd`.

**Design it follows:** [2026-12-24-numbers-and-bits.md](2026-12-24-numbers-and-bits.md). Its writing style, lesson parts (explain, predict, fix, write), licence rules and "Done when" list apply to each level here.

| Level | Directory | Pack ID | Milestone |
|---|---|---|---|
| 3. Functions and the stack | `level-3-functions-stack` | `functions-stack` | 19 |
| 4. Talking to Linux | `level-4-linux` | `linux` | 20 |
| 5. Reading compiled code | `level-5-compiled-code` | `compiled-code` | 21 |
| 6. Floating point and SIMD | `level-6-float-simd` | `float-simd` | 22 |

## Level 3: Functions and the stack

First Steps already covers `call`, `ret`, the register table of the calling convention, `push rbx` in the called function, and a first mention of alignment and `rbp`. These lessons start from the caller's side and from functions that need memory of their own.

| # | Lesson | Predict | Fix | Write |
|---|---|---|---|---|
| 1 | Room on the stack | How far `rsp` moves for `push rbp` and `sub rsp, 32`; the value loaded from a local | A function that returns without giving its room back, so `ret` pops a local | `distinct`, which counts the different digits of a number with a 10-byte local array |
| 2 | Keeping values across a call | `rcx` and `rbx` after a call that uses both correctly | A loop whose counter lives in `rcx` and is lost in the call | The sum of a function's results over an array |
| 3 | Functions that call themselves | How far `rsp` has moved three calls deep; the value waiting in the outer frame | A factorial that keeps `n` in a register the inner call overwrites | `fib`, which has two calls and a value to keep between them |
| 4 | Calling C | `rsp` modulo 16 inside `main`; the result of `strlen` | A `printf` of a decimal number that crashes because the stack is off by 8 | The comparison function that `qsort` calls |

| # | Exercise | Uses | Adapted from Exercism |
|---|---|---|---|
| 5 | Practice: Armstrong numbers | A helper function called in a loop | `armstrong-numbers` |
| 6 | Practice: Matching brackets | The stack as a list of what is still open | `matching-brackets` |
| 7 | Practice: Keep or discard | A function passed as an argument, `call` through a register | `strain` |

Notes for the programs:

- A prediction is matched by line, so one inside a recursive function would fire on the first call. In lesson 3 the question and the answer sit on lines that run only in the base case, or after the calls have returned.
- New stack memory is often zero, which hides a `distinct` that never clears its array. `_start` fills that part of the stack with other values first.
- Lesson 4 sets `link_libc`, which holds for the whole folder, so `explore.s` starts at `main` too. The debugger's first stop in `main` is checked with both assemblers before a question goes near it.
- Lesson 4 ends with a return from `main`. Leaving through the exit system call can lose text that `printf` still holds. That happens when the output is a pipe, as in Run Tests. In a terminal, as in Run, a finished line normally still appears.
- The list for `qsort` holds values whose difference does not fit in 32 bits, so a comparison by subtraction fails.

## Level 4: Talking to Linux

First Steps uses `write` and `exit`. Level 2 left the `read` call in `read_line` unexplained; lesson 2 explains it.

| # | Lesson | Predict | Fix | Write |
|---|---|---|---|---|
| 1 | When a call fails | `rax` after a good `write`; `rax` after a `write` to descriptor 99 (-9) | A program that never looks at `rax` and reports success | `check`, which ends the program with status 1 when a result is negative |
| 2 | Reading input | `rax` after reading a typed line, newline included; the string length after it is cut | An echo that writes the whole buffer and not the bytes it read | A loop that reads to the end of the input in 64-byte pieces and counts lines |
| 3 | Files | The first descriptor `open` returns (3); `rax` from `read` at the end of a file (0) | A misspelled file name whose error (-2) is used as a descriptor | A program that prints a file |
| 4 | Program arguments | `argc` at `[rsp]`; the first byte of `argv[1]` | A loop that starts at `argv[0]` and reads the program's name as a number | `parse`, which turns text into a signed number |

| # | Exercise | Uses | Adapted from Exercism |
|---|---|---|---|
| 5 | Practice: Two-fer | Putting an answer together from pieces | `two-fer` |
| 6 | Practice: Rotational cipher | A filter over the whole input | `rotational-cipher` |
| 7 | Practice: Run-length encoding | State kept between characters, printing numbers | `run-length-encoding` |

From here on the learner of an exercise writes `_start` too. Files are only read, so a lesson never changes the folder. The file in lesson 3 is larger than the buffer, so one `read` is not enough. Descriptor 3 is confirmed in a debug session of the IDE first, because an inherited descriptor would change it. `argv[0]` is a path in a temporary folder that differs on every run, so the broken program in lesson 4 must go wrong in a way that does not depend on it. Numbers of system calls come from the kernel's table, not from memory.

## Level 5: Reading compiled code

The compiled code comes from short C functions written for these lessons and built with GCC. Each file names the compiler version and flags. The listing is trimmed to the function and labels get readable names, and the page says so.

AT&T code stays in a file of its own without `io64.s`. The macros expand to Intel syntax where they are used, and the IDE reads a whole file by its last syntax directive.

| # | Lesson | Predict | Fix | Write |
|---|---|---|---|---|
| 1 | The same function at -O0 and -O2 | The argument read back from `[rbp - 24]`; the result of both versions | A translation of a C function that mixes up two locals | A short C function in assembly |
| 2 | AT&T syntax | `eax` after `movl 4(%rbx,%rcx,4), %eax`; the result of `subl %ecx, %eax` | A translation to Intel syntax with two operands left in AT&T order | The Intel version of an AT&T function |
| 3 | Branches a compiler hides | The value picked by a `cmov`; the entry a jump table uses | A `switch` without its range check, which jumps to a bad address | A `switch` with a jump table |
| 4 | Division without `div` | The high half after a multiplication by 0xCCCCCCCD; -9 divided by 8 with `sar` alone (-2) | A signed division by 8 without the correction for negative numbers (-1) | Division by 10 with a multiplication and a shift |

Three puzzles take the place of the Exercism exercises. Each is a compiled function without its C source, and the learner finds an input it accepts. The answer goes in one marked line of `main.s`, and the test expects `accepted`.

| # | Puzzle | What to work out |
|---|---|---|
| 5 | Puzzle: One number | Arithmetic that can be undone step by step |
| 6 | Puzzle: Four in one | Four small numbers unpacked from one value with masks and shifts |
| 7 | Puzzle: A word | A loop that combines each letter with its position |

The puzzles are original. The idea of finding an accepted input is old and common; nothing is copied from the CMU bomb lab or pwn.college. The solution folder contains the answer, so Show Solution gives it away, and the page says that too.

## Level 6: Floating point and SIMD

Only SSE and SSE2 instructions, which every x86-64 processor has. AVX is mentioned and not used, so no lesson fails on an older machine.

| # | Lesson | Predict | Fix | Write |
|---|---|---|---|---|
| 1 | Numbers with a fraction | `cvttsd2si` of 2.9 (2); the bits of 1.0 read as an integer | An integer loaded with `movsd` where `cvtsi2sd` is needed | The average of an array of integers, in hundredths |
| 2 | Comparing decimals | Whether `je` is taken for 0.1 + 0.2 against 0.3; CF after `comisd` | A signed jump after `comisd`, which reads flags that instruction clears | The largest item of an array of doubles |
| 3 | Four numbers at once | One lane after `paddd`; one lane after `pshufd` | `movaps` on an address that is not a multiple of 16, which crashes | The sum of an array of 4-byte integers, four at a time, with a tail |
| 4 | Comparing 16 bytes | The mask from `pcmpeqb` and `pmovmskb`; the position `bsf` finds in it | A search that uses `bsf` on a mask of 0, whose result Intel leaves undefined | Counting one character in a text, 16 bytes at a time |

| # | Exercise | Uses | Adapted from Exercism |
|---|---|---|---|
| 5 | Practice: Darts | Comparing distances without a square root | `darts` |
| 6 | Practice: Space age | Division, a table of constants | `space-age` |
| 7 | Practice: Hamming distance | Comparing two strings 16 bytes at a time | `hamming` |

`io64.s` prints integers only. Results are scaled and printed as whole numbers, as in "hundredths" above, so tests never depend on how a decimal is rounded for printing. `cvttsd2si` cuts and `cvtsd2si` rounds, so they can differ by 1: the final conversion is in the supplied code. `GET_DEC` reads integers too, so Darts takes its coordinates in tenths.

`popcnt` came later than SSE2. The bits of a mask are counted with a loop, as in "Count the 1 bits". The Exercism strands for Hamming distance are short, so longer ones are added with differences after byte 16 and in the tail.

A prediction compares integers, so it asks for a converted value, a lane, or a flag.

## Changes to the IDE

1. **Level 3: the grading test follows the project file.** `TestBuiltinLessonsGrade` builds without `link_libc` and runs without `args`, so it could not check the C or argument lessons. It will read both from the variant's `.asmide.json`, as Run Tests does.
2. **Level 4: negative predictions stay negative.** A typed -9 is shown as 18446744073709551607 in "You predicted". A prediction and its answer are shown as signed when the top bit is set, whichever of the two the learner got wrong. The hex value stays beside the answer. Existing explanations that quote the large number are checked.

No new check kind, schema change or dependency. Anything else found while going through a lesson by hand is fixed with its own test and named in the report.

## What tests cannot see

A program that uses `div` passes the tests of "Division without `div`", and a plain loop passes the SIMD tasks. Those steps also use the existing `source_uses` check: no `div` or `idiv` in level 5, and `paddd` or `pcmpeqb` present in level 6, with the starter free of that instruction. Where no such check fits, the page says what the tests do not cover.

## Risks

- **`gcc` is needed for one lesson.** `--doctor` already checks for it, and the page says what the error looks like without it.
- **C library versions differ.** The crash in lesson 3.4 comes from an aligned store in `printf`, seen with glibc 2.44. The fix step checks `rsp` modulo 16, which holds everywhere, and not the crash.
- **Compiler output changes** with each GCC release. The listings are stored in the lessons, so the learner sees what the page describes.
- **One set of arguments per project.** Every test of lesson 4.4 runs with the same `args`. The program also reads numbers from its input, so there can be several tests of `parse`.
- **A crash or endless loop** is part of some fix steps. Run and Run Tests stop after a few seconds.
- **Labels named like Intel keywords.** In Intel syntax GAS reads `[rip + word]` as the number 2, without an error, where Clang reads the label. `byte`, `word`, `dword`, `qword`, `offset` and the like are not used as labels.
- **Clang.** Every variant runs with both assemblers from the first commit.

## Sources

System V x86-64 ABI, Intel manual, GAS manual, Linux man-pages and the kernel's system call table, GCC manual, and Exercism (MIT) for the nine practice tasks in levels 3, 4 and 6. Each URL is opened before it is listed and its licence read. No pwn.college material.

## Tasks

Each level is finished, checked and shown before the next one starts.

- [x] **Level 3.** a. Grading test follows `.asmide.json`. b. Lessons 1 and 2. c. Lessons 3 and 4. d. Practice 5 to 7. e. Docs and Milestone 19. f. Final checks.
- [x] **Level 4.** a. Negative predictions. b. Lessons 1 and 2. c. Lessons 3 and 4. d. Practice 5 to 7. e. Docs and Milestone 20. f. Final checks.
- [x] **Level 5.** a. Lessons 1 and 2. b. Lessons 3 and 4. c. Puzzles 5 to 7. d. Docs and Milestone 21. e. Final checks.
- [x] **Level 6.** a. Lessons 1 and 2. b. Lessons 3 and 4. c. Practice 5 to 7. d. Docs and Milestone 22. e. Final checks.

Programs and tests come before text. For each program, the mistakes a learner is likely to make are run as well, and a mistake that passes every test means the test data is improved. Final checks are the parts of `make ci`, `make check-links`, and one lesson and one exercise completed by hand in the app.
