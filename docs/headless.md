# Command Line (No Window)

`ayra-ide` has four modes that build or read programs without opening a window, and [`--doctor`](#--doctor), which checks the tools they need. None needs a display server. Flags go before the file or directory.

```bash
ayra-ide --headless --break 12 --mem result prog.asm          # one debug snapshot
ayra-ide --grade --tests tests/ --format text submissions/    # batch grading
ayra-ide --size --format text prog.s                          # section and symbol sizes
ayra-ide --disasm --symbol _start --format text prog.s        # static disassembly
ayra-ide --doctor                                             # installed tools and versions
```

`.asm` and `.nasm` files are built with NASM, everything else with GAS; `--assembler gas|nasm|clang` overrides that. `--headless` also follows the project: without `--assembler`, the `assembler` in the `.ayra.json` beside the file wins over the extension, as in the window, and it is an error if that assembler is not installed. Clang is used only when one of these asks for it.

These modes ignore your `config.json` and [source annotations](debugging.md#source-annotations). Results go to stdout and messages to stderr; `--help` prints every flag to stderr.

| Exit code | Meaning |
| --- | --- |
| `0` | Success |
| `1` | The program, build or a testcase failed |
| `2` | Usage or I/O error |

`Ctrl+C` or `SIGTERM` ends the run early: the program is killed and its build directory removed. `--headless` then writes the snapshot at that moment and exits `1`; `--grade` exits `2` without a report.

## `--headless FILE`

Builds `FILE`, runs it under GDB and prints one snapshot. The file's directory is opened as the workspace, so its [`.ayra.json`](configuration.md#project-configuration-ayrajson) applies.

| Flag | Default | Meaning |
| --- | --- | --- |
| `--break 4,9` | none | Breakpoint lines; the program runs to the first one reached |
| `--steps N` | `0` | Single instructions to execute after the stop |
| `--until-exit` | off | Run to the entry of `exit` / `exit_group`; not with `--break` |
| `--stdin FILE` | empty | Program input, followed by end-of-file |
| `--mem EXPR` | none | Memory to include: a register, address, `reg+n` or symbol |
| `--mem-len N` | `128` | Bytes of memory, 1 to 4096 |
| `--format` | `json` | `json` or `text` |
| `--timeout SEC` | `10` | Limit for the whole run |

With none of `--break`, `--steps` and `--until-exit`, the snapshot is the state before the first instruction.

A breakpoint on a line without an instruction binds to the next one. If that is the program's first instruction, as with a break on the `_start:` label line, the run has already passed it and ends without stopping: give the instruction's own line, or no `--break` for the entry state.

The exit code is `1` when the build or launch fails, the run times out, the program crashes, it ends before the requested stop, the debugger cannot resume it, or `FILE` is a compiled binary. The snapshot at that moment is still written; a build failure lists its `diagnostics`. A `--mem` expression that fails does not change the exit code: check `memory.error`, and `bytes` for `??`.

### Snapshot Schema

`schema` is `1`. Changing or removing a field bumps it.

| Field | Type | Meaning |
| --- | --- | --- |
| `schema` | number | Schema version |
| `assembler` | string | `gas`, `nasm` or `clang` |
| `syntax` | string | `intel` or `att` |
| `state` | string | `idle`, `starting`, `stopped` or `running` |
| `status` | string | Status-bar text |
| `stop_reason` | string | `entry` or GDB's reason, such as `breakpoint-hit` (omitted when empty) |
| `signal` | string | Signal name (omitted when empty) |
| `file`, `line` | string, number | Source position of the stop, 1-based (omitted when unknown) |
| `instruction` | string | Instruction at RIP (omitted when empty) |
| `registers` | array | `name` (lower case), `value`, `changed` (omitted when false) |
| `flags` | array | `name`, `set` |
| `stack` | array | `offset` from RSP, `address`, `value`, `symbol` (omitted when empty) |
| `memory` | object | `expr`, `address`, `bytes`, `error` (omitted when empty); present only with `--mem` |
| `diagnostics` | array | `file` (relative to the workspace, or the assembler's path for a file outside it), `line`, `col` (omitted when unknown), `severity` (`error` or `warning`), `message` |
| `console` | array | Console lines, including program output |

64-bit values (`value`, `address`) are strings of `0x` plus 16 lowercase hex digits, because JSON numbers lose precision above 2^53. `bytes` is one string with two hex digits per byte and `??` for a byte that could not be read.

## `--grade --tests TESTS_DIR PROGRAMS_DIR`

> **Warning: programs are not sandboxed.** Every program runs on your machine with your user's access: it can read, change or delete your files and use the network. The time limit and output cap do not prevent this. Run untrusted submissions only in a throwaway container or virtual machine with no network and no personal files. The same applies to `--headless` and `Run Testcases`, which also run the program.

Builds every `.s`, `.asm` and `.nasm` file (in any letter case, symlinks included) directly in `PROGRAMS_DIR` as a standalone program and runs each against every testcase. Includes next to a program resolve. `.ayra.json` in that directory does not affect the graded build, but `--dump` debugs through the workspace, which applies it: with build flags, `args` or `link_libc` set, the dumped program can differ from the graded one. A build failure or a timeout is that program's result; grading continues. Programs run without arguments, and processes they leave running are killed when the case ends.

| Flag | Default | Meaning |
| --- | --- | --- |
| `--tests DIR` | required | Testcase directory |
| `--timeout SEC` | `5` | Limit per testcase |
| `--format` | `json` | `json` or `text` |
| `--dump` | off | Add each case's final registers and memory, by running the program a second time under GDB with the same `--timeout` |
| `--mem EXPR`, `--mem-len N` | none, `128` | Memory section of the dump; only with `--dump` |

### Testcases

Each `NAME.out` file in the testcase directory is one testcase. `NAME.in` (optional) is the program's stdin and `NAME.exit` (optional, default `0`) the expected exit code. Stdout must match byte for byte. The files may be symlinks to anywhere, but must be regular files of at most 64 MiB together. See [Testcase Layout](configuration.md#testcase-layout).

A failed case's `diff` joins these with `; `:

| Message | Cause |
| --- | --- |
| `timed out after 5s` | Nothing else is compared |
| `output exceeded 1 MiB` | Stdout is not compared |
| `stdout: missing final newline` / `unexpected final newline` | The only difference |
| `stdout line N: expected "a", got "b"` | First differing line (`end of output` for a missing side); a long line is cut to the text around the difference, with `...` at each cut |
| `exit code: expected 0, got -1 (killed by a signal)` | Wrong exit status |

### Report Schema

`schema`, `passed_programs`, `total_programs` and `programs`. Each program has `file`, `assembler`, `build_ok`, `build_log` (on failure), `passed`, `total` and `cases`. Each case has `name`, `pass`, `exit_code`, `want_exit`, `duration_ms`, and when they apply `timed_out`, `truncated`, `diff`, `final` (a snapshot, with `--dump`) or `final_error`. A program passes when it builds and every case passes.

## `--size FILE`

Builds `FILE` and lists its loadable sections (`code`, `data`, `rodata`, `bss`) in file order and its symbols, largest first. `--format` is `json` (default: `schema`, `sections`, `symbols`, `total`) or `text`. `.ayra.json` does not affect the build.

A function has the size its source records (`.size` in GAS, `global f:function (f.end-f)` in NASM), which includes the labels inside it. Assemblers record no reliable size for other labels, so theirs is the distance to the next symbol in its section, or to the section's end; alignment padding counts toward the label before it. NASM local labels (`parent.local`) are part of their parent, and the linker's own `__bss_start`, `_edata` and `_end` are not listed. The IDE command `Show Size Report` prints the same tables in the Console.

## `--disasm FILE`

Disassembles `FILE` with `objdump` (binutils) without running it. An ELF file is read as it is; anything else is built first, as in `--size`, and `.ayra.json` does not affect the build.

- `--syntax intel|att`: x86 syntax, `intel` by default.
- `--symbol NAME`: only from that symbol up to the next one in its section, local labels included. It starts decoding at the symbol, so it reaches code past the output cap.
- `--format json|text`: `json` by default.

Exit status is `0` on success, `1` when a source file does not build, and `2` for bad options, an unknown symbol or a file that cannot be disassembled.

A listing stops after 32 MiB of `objdump` output (about 500,000 instructions). It then has `truncated: true`, a warning goes to stderr and the exit status is still `0`.

### Disassembly Schema

```json
{"schema": 1, "path": "a", "machine": "EM_X86_64", "entry": 4198400, "syntax": "intel", "truncated": false,
 "insns": [{"addr": 4198418, "section": ".text", "bytes": "e8 00 00 00 00", "text": "call   401017 <f>", "target": 4198423, "symbol": "f"}]}
```

`path` is `FILE` as given. Each instruction has `addr`, `section`, `bytes` and `text`, and when they apply `label` (the symbol at `addr`), `target` (where a direct jump or call goes), `ref` (the address `objdump` notes for a memory operand) and `symbol` (the name `objdump` or a relocation gives the operand). In an object file every section starts at address 0, and a relocated operand has no `target` or `ref`. Its `symbol` may carry an offset, as in `.data+0x8`; of an instruction with two relocations, it is the first one's, and only the text format shows both.

## `--doctor`

Lists the external tools with their paths and versions, one per line. It takes no file and no other flag.

| First word | Meaning |
| --- | --- |
| `ok` | Found, and its version command works |
| `warn` | GDB older than 12, the oldest version tested |
| `opt` | An optional tool that is not installed: `clang` (the Clang assembler), `rr` (Record and Replay), `qemu-system-x86_64` (boot sectors and kernels), `claude` or `codex` (AI Explain through Claude Code or Codex) |
| `MISSING` | A required tool that is not on `PATH`: `as`, `ld`, `objdump`, `gcc`, `gdb` or `nasm` |
| `BROKEN` | Found, but its version command fails; this counts for optional tools too |

`claude` and `codex` are started only to print their version.

The exit status is `1` when a line says `MISSING` or `BROKEN`, and `0` otherwise.

## Limits

- Under the debugger (`--headless`, `--dump`) stdin is a file, while stdout and stderr are a terminal.
- `--until-exit` and `--dump` make GDB check every system call, so a program that makes hundreds of thousands of them may need a larger `--timeout`.
- An exit through `int 0x80` is caught too, but `console` names the call by its 64-bit number (`write` for 32-bit `exit`).
- In a program with threads, `--until-exit` and `--dump` stop at `exit_group` or at the `exit` of the last thread. `console` also names the `exit` of each thread before it.
- Stdout and stderr are each capped at 1 MiB; the console keeps the last 400 lines.
- A memory dump is at most 4096 bytes.
- Each build in `--grade`, `--size` and `--disasm` may take 10 s, and `objdump` 20 s. `--timeout` does not change these limits.
- The "final state" is the entry of `exit` / `exit_group`, or the crash stop.
