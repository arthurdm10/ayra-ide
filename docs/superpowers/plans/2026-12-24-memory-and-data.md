# Memory and Data: Third Lesson Pack

**Goal:** Ship level 2: four small lessons and three practice exercises about finding, reading and changing data in memory.

**Status:** approved 2026-12-24.

**Branch:** `feat/memory-and-data`, from `feat/numbers-and-bits`.

**Design it follows:** [2026-12-24-numbers-and-bits.md](2026-12-24-numbers-and-bits.md). Its writing style, lesson parts (explain, predict, fix, write), licence rules and "Done when" list apply here unchanged. It also holds the table of all levels.

## What the learner already knows

First Steps, "Memory, the stack and output", covers the four sections, one load, one `lea`, one indexed address, one byte store and the idea of little-endian order. Level 1 covers `movzx`, `movsx`, masks, shifts and division. These lessons start from there: whole arrays, text, and records with several fields.

## The lessons

| # | Lesson | Predict | Fix | Write |
|---|---|---|---|---|
| 1 | Walking an array | The address after two steps by index and by pointer; what `[rbx + rcx*8]` loads from an array of 4-byte integers | A sum of 4-byte integers that uses a scale of 8, so it skips items and then reads past the end | The largest item of an array |
| 2 | Arithmetic with `lea` | `lea rax, [rdi + rdi*4]` with 7 in `rdi` (35); ZF before and after a `lea` that gives 0 | `mov` written where `lea` was meant, which crashes on the address it computes | The item at a row and column of a grid stored row by row |
| 3 | Text ends with a zero | Each byte a loop loads from "Hi!", and the last one; the length without the zero | A string made with `.ascii`, so its length includes the text stored after it | Turn a string into capitals in place, leaving other characters alone |
| 4 | Records and byte order | Four bytes loaded as one number, then after `bswap`; the offset of an 8-byte field that follows a 1-byte one | A record read with offsets that ignore the padding | Read a length stored highest byte first, as network formats store it |

## The practice exercises

| # | Exercise | Uses | Adapted from Exercism |
|---|---|---|---|
| 5 | Practice: Reverse a string | Two pointers, byte loads and stores | `reverse-string` |
| 6 | Practice: Count the letters of DNA | A string and an array of counters | `nucleotide-count` |
| 7 | Practice: Binary search | Indexes, a sorted array, halving | `binary-search` |

As in level 1, a supplied `_start` reads the input and prints the result, and the learner writes only the function. All three exist in Exercism's x86-64 track under MIT, and were opened on 2026-12-24.

- **Reading text.** The I/O include has `GET_DEC` but nothing that reads a line. The supplied `_start` of exercises 5 and 6 uses the `read` system call and puts the zero at the end itself, marked as code the learner can skip. Level 4 teaches that call.
- **Binary search input.** `_start` holds the arrays from Exercism's cases and reads which one to use and the value to find, so each case is still a separate test.

## Changes to the IDE

None planned: no new check kind, no schema change, no new dependency. Completing the lessons by hand led to two fixes: a step opens at the top of its page, and typed quotes are no longer doubled. The directory is `level-2-memory-data` and the pack ID is `memory-data`.

## Risks

- **Reading past the end** may not crash, because the bytes after a small array are usually mapped. The fix step of lesson 1 must show a wrong sum with a known value, so the data after the array is part of the program.
- **Clang and addresses.** Clang reads a plain constant symbol as a memory address, which broke a First Steps solution. Every variant runs with both assemblers from the first commit.
- **Predictions of addresses** differ between machines. Ask for a distance or a loaded value, never for an address.

## Sources

Intel manual (addressing, `lea`, `bswap`, `movs` family), GAS manual (data directives, `.balign`), System V x86-64 ABI (size and alignment of types). Exercism for the three practice tasks. Each URL is opened before it is listed, and the licence is read from the source of the page when it has one.

## Tasks

- [x] **1. Lessons 1 and 2.** Programs and tests first, then the text.
- [x] **2. Lessons 3 and 4.**
- [x] **3. Practice 5 to 7**, with Exercism's cases and its MIT notice.
- [x] **4. Docs.** `docs/tutorials.md`, `README.md`, `CHANGELOG.md`, and a Milestone 18 entry in the roadmap.
- [x] **5. Final checks.** `make ci`, `make check-links`, and one lesson and one exercise completed by hand in the app.
