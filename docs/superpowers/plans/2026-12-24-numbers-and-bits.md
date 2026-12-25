# Numbers and Bits: Second Lesson Pack

**Goal:** Ship the first level after First Steps: four small lessons and three practice exercises about how numbers are stored, resized, masked and divided.

**Design it follows:** [2026-12-21-interactive-tutorials-engine.md](2026-12-21-interactive-tutorials-engine.md) (lesson format, checks, prediction rules). The authoring conventions there still apply.

**Branch:** `feat/numbers-and-bits`, from `d28c238`.

## Where this pack sits

| Level | Topics | Status |
|---|---|---|
| First Steps | Registers, flags, loops, memory, functions | shipped |
| **1. Numbers and bits** | Signed and unsigned, sizes, masks, shifts, division | **this plan** |
| 2. Memory and data | Addressing, arrays, strings, `lea`, byte order | later |
| 3. Functions and the stack | Stack frames, saved registers, recursion, calling C | later |
| 4. Talking to Linux | Input, files, error codes, arguments | later |
| 5. Reading compiled code | C to assembly, AT&T syntax, disassembly puzzles | later |
| 6. Floating point and SIMD | Decimals, then several values at once | later |

Debugging is used in every level and has no level of its own. Levels 2 to 6 are planned one at a time, after learning from this one.

## The lessons

Every small lesson has four parts: explain, predict in the debugger, fix a broken program, write a few lines. First Steps already teaches writes to `al` and `eax`, wrap-around, and `jl` against `jb` on -1. These lessons start from there and do not repeat it.

| # | Lesson | Predict | Fix | Write |
|---|---|---|---|---|
| 1 | Signed or unsigned? | The byte 200 compared with 100, as `jl` and as `jb`; CF and OF after an 8-bit add | A program that picks the larger of two file sizes with a signed jump | Clamp a signed value to a range |
| 2 | Changing size | `rax` after `mov al`, `movzx`, `movsx rax` and `movsx eax` from the byte -5 | A sum that is wrong because old upper bits stay in the register | Add up signed bytes |
| 3 | Masks and shifts | `and`, `or`, `xor`, then `shr` against `sar` on a negative number | A field extracted with the shift and mask in the wrong order | Unpack red, green and blue from one colour value |
| 4 | Division and `rdx` | Quotient and remainder of 200 / 7; -7 / 2 with `idiv` (-3) against `sar` (-4) | A crash (SIGFPE) from a leftover value in `rdx` | Turn seconds into minutes and seconds |

The practice exercises have a short task page and a test page. A supplied `_start` reads a number with `GET_DEC`, calls the learner's function and prints the result, so each exercise has several test inputs. The learner writes only the function.

| # | Exercise | Uses | Adapted from Exercism |
|---|---|---|---|
| 5 | Practice: Leap year | Division, conditions | `leap` |
| 6 | Practice: Count the 1 bits | Masks, shifts, a loop | `eliuds-eggs` |
| 7 | Practice: Collatz steps | All of the above | `collatz-conjecture` |

All lessons are GAS with `.intel_syntax noprefix`, and must also build and pass with the Clang assembler. NASM versions came later, with Milestone 23.

## Writing style

Lesson text, hints and explanations go through the `/humanizer` skill. For this pack that means:

- Plain technical voice, matching First Steps. No jokes, slogans or cheerleading.
- No em or en dashes, no bold lead-ins, no "let's", no summary that repeats the page.
- Sentences of different lengths. One concrete number instead of a general claim.
- State what goes wrong and what the learner will see on screen.

Sample, the start of lesson 4's crash step:

> Run main.s and it dies before printing anything. The console reports SIGFPE, a floating point exception, which is an odd name for this because the program has no floating point in it. Linux sends the same signal when an integer division fails.
>
> The div instruction divides a 128-bit number. The upper half comes from rdx and the lower half from rax, whether or not you put anything in rdx. Here rdx still holds 7 from an earlier line, so the program is dividing a number far larger than 100. The quotient does not fit in rax, and the processor gives up.

## Changes to the IDE

1. **Pack headings in the Learn tab.** Keep the pack titles that `LoadEmbedded` returns, add `PackTitle` to `LessonSummary`, and draw a heading where the pack changes. Colours and fonts come from the theme.
2. **Exercism's MIT notice.** Each practice exercise carries `EXERCISM-LICENSE.txt` in its variant folder (`gas/`), so the notice ships inside the app and is copied next to the learner's files. The loader rejects a lesson with an `adapted` source and a variant without a `*-LICENSE.txt`.

There are no new check kinds, no schema change and no new dependency. The directory is `level-1-numbers-bits`, which sorts after `first-steps` and leaves room for later levels. The pack ID is `numbers-bits`.

## Sources

Facts come from the Intel manual, the GAS manual and the Linux `signal(7)` page. Exercism supplies the practice tasks and test cases (MIT, `adapted: true`); their text is rewritten. Every URL is opened before it is listed, with licence and access date. No pwn.college material is used.

## Tasks

- [x] **1. Pack headings.** Failing test first: the catalog exposes both pack titles, and the Learn tab draws each heading once.
- [x] **2. Licence check in the loader.** Failing test first, in `TestLoadRejects`.
- [x] **3. Lessons 1 and 2.** Programs and tests first, then the text.
- [x] **4. Lessons 3 and 4.**
- [x] **5. Practice 5 to 7.**
- [x] **6. Clang coverage.** Run `TestBuiltinLessonsGrade` with GAS and Clang for every `gas` variant.
- [x] **7. Docs.** `docs/tutorials.md`, `README.md`, `CHANGELOG.md`, and the roadmap entry.

## Done when

- Every solution passes its tests and every starter fails them, in GAS and Clang.
- Every prediction is replayed in GDB against the shipped files and matches its explanation.
- Every broken program fails in the way its lesson describes.
- `make check-links` and `make ci` pass.
- The pack has been opened in the running IDE, with one lesson and one practice exercise completed by hand.
