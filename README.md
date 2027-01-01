<p align="center">
  <img src="assets/icons/hicolor/256x256/apps/ayra-ide.png" alt="" width="112" height="112">
</p>

# Ayra IDE

Ayra is an IDE for writing and debugging x86-64 assembly on Linux. It is a native app written in Go with [Gio](https://gioui.org/), and it builds your code with GAS, NASM or Clang.

You press F5 and step through your program one instruction at a time, with the registers, flags, stack and memory next to the source. If you are new to assembly, there are 59 lessons built in. If you want to know what someone else's program does, you can open the binary and read it.

![Paused inside a loop that multiplies four floats at a time. The editor shows what each step changed, and the panels on the right show the flags, registers and vector lanes.](docs/images/debugger.png)

> **Built with AI.** AI models (Anthropic's Claude, through Claude Code) write the code, tests, documentation and lessons of this project, under a person's direction. The logo is AI-generated too. The lessons are based on the sources in [Credits](docs/credits.md), but they can still be wrong. If something in a lesson looks off, check it against its sources and please open an issue.

## Features

- Builds with GAS, NASM or Clang, and shows errors on the lines that caused them
- Step forward and backward, with conditional breakpoints, watchpoints and syscall catchpoints
- Registers, flags, vector lanes, stack and memory, editable while the program is paused
- Stack frames with labeled return addresses, and a guard that catches whatever overwrites one
- A trace table with the values from each pass of a loop
- Record a run with rr and replay it
- Boot sectors and kernels, booted in QEMU and debugged from 16 to 64-bit code
- Disassembly, cross-references and control-flow graphs for any x86-64 ELF file
- Completion, instruction docs on hover, rename and a formatter
- 59 interactive lessons, each for GAS and NASM
- Six themes, VS Code theme import and VS Code, JetBrains or GDB shortcuts
- Command-line modes for snapshots, disassembly and grading programs against tests

## Debugging

Ayra runs GDB for you and works with versions 12 to 18. After each step, the editor shows what the line changed, and the flags panel says why: `ZF=0`, "sum is non-zero". You can edit registers, flags and memory while the program is paused.

Breakpoints can have conditions, skip counts and log messages. There are hardware watchpoints and syscall catchpoints, and you can type GDB commands yourself in the console. Vector registers can be read as floats or integers of different sizes. When a program crashes, Ayra explains the signal and the address in plain language. It also warns you when a function breaks the System V calling convention, for example by overwriting `rbx` without restoring it.

The Stack tab groups the stack by function call and labels return addresses and saved registers. Guard one of them, and the program stops at the instruction that writes over it.

You can step backward too, either with GDB's own recording or by recording a whole run with [rr](https://rr-project.org) and replaying it. To see what a loop does, pick a line and the trace table lists the registers and memory for each pass. The [debugging guide](docs/debugging.md) covers all of this.

## Lessons

![A lesson about flags, paused before a compare. The lesson asks what the zero flag will be.](docs/images/lesson.png)

The Learn tab starts with your first program and goes on to memory, functions, system calls, compiled code, floating point and SIMD. One group of lessons is about finding bugs, and in the last group you build a small `wc`. Every lesson comes in a GAS and a NASM version.

Lessons run in the real editor and debugger. Some stop at an instruction and ask you to predict the result before you step over it, and others run tests on the code you wrote. When you only want to try an instruction or two, open a scratchpad and press `Ctrl+Enter` to run the program through the line you are on. More in [Tutorials](docs/tutorials.md).

## Reading binaries

![The control-flow graph of a binary search, in a dark, color-blind safe theme.](docs/images/graph.png)

Open any x86-64 ELF file to get its disassembly, symbols, strings and cross-references, or draw a function as a graph. Opening a file only reads it. Nothing runs until you choose Debug Binary and confirm. See [Binary analysis](docs/binary-analysis.md).

## Editing

The editor has completion, signature help, hover documentation for instructions, go to definition, find references, rename, code folding and a formatter. Build errors show up on the line that caused them, and `F8` jumps to the next one. Projects are plain folders, with an optional `.ayra.json` for the entry file, include paths and flags.

There are six themes, including high-contrast ones and one for color-vision deficiency. You can write your own or import one from VS Code. Fonts can be set per panel, the whole interface scales, and every panel can be reached from the keyboard. Shortcuts follow VS Code by default, with JetBrains and GDB presets.

An optional "Explain with AI" command sends the lines you select, and the registers and top of the stack if the program is paused, to a local model, a hosted one, Claude Code or Codex. It is off until you turn it on, and it shows you the exact text before sending it. See [AI Explain](docs/ai-explain.md).

## What it can't do

- It runs only on Linux x86-64. Windows and macOS are not supported yet.
- Screen readers can't read it. Gio does not pass accessibility information to desktop screen readers, so they see one blank window.
- It does not sandbox anything. Building, running or debugging a project runs its code with your permissions, and its [build flags](docs/configuration.md#project-configuration-ayrajson) can run commands too. Use a virtual machine for code you don't trust.

## Build it

> **Using an AI agent?** Paste this into it: *Install Ayra IDE by following https://raw.githubusercontent.com/arthurdm10/ayra-ide/main/docs/install.md*

There are no binary releases yet, so you build it from source. You need Go 1.27.5 or newer, GCC, binutils, GDB 12 or newer, NASM, and the headers Gio uses. On Ubuntu 24.04 or newer:

```bash
sudo apt install gcc libc6-dev binutils gdb nasm make pkg-config \
  libwayland-dev libx11-dev libx11-xcb-dev libxcursor-dev libxfixes-dev \
  libxkbcommon-dev libxkbcommon-x11-dev libegl-dev libgles-dev
```

The [installation guide](docs/install.md) has the packages for Debian, Fedora and Arch Linux, and a way to get Go if your distribution's version is too old.

Then:

```bash
git clone https://github.com/arthurdm10/ayra-ide.git
cd ayra-ide
make build
./ayra-ide --doctor   # checks that the tools are installed
./ayra-ide            # or: ./ayra-ide <folder or file>
```

`make install` puts it in `~/.local` with an icon and a menu entry, and `make uninstall` removes it. `go install` does not work, because the editor component comes from a fork that `go.mod` points to.

A few more tools are optional: `clang` as a third assembler, `rr` for record and replay, `qemu-system-x86_64` for boot sectors and kernels, and `fontconfig` to list your fonts. File dialogs need an `xdg-desktop-portal` backend, `zenity` or `kdialog`, and moving files to the trash needs `gio`.

## Without a window

Some features also work from a terminal or a script, with no display:

```bash
./ayra-ide --headless --until-exit prog.s                     # debug snapshot as JSON
./ayra-ide --grade --tests tests/ --format text submissions/  # run tests on many programs
./ayra-ide --size --format text prog.s                        # section and symbol sizes
./ayra-ide --disasm /bin/true                                 # disassembly as JSON
```

The flags and output formats are in [Command line](docs/headless.md). `--grade` runs every submission without a sandbox, so read the warning there first.

## Documentation

- [Installation](docs/install.md)
- [Debugging](docs/debugging.md)
- [Boot sectors and kernels](docs/bare-metal.md)
- [Tutorials](docs/tutorials.md)
- [Binary analysis](docs/binary-analysis.md)
- [Command line](docs/headless.md)
- [Keyboard shortcuts](docs/shortcuts.md)
- [Configuration](docs/configuration.md), including `.ayra.json`
- [Themes](docs/theming.md)
- [AI Explain](docs/ai-explain.md)
- [Known limitations and technical debt](docs/tech-debt.md)
- [Changelog](CHANGELOG.md)

## Contributing

Bug reports, lesson corrections and pull requests are welcome. [CONTRIBUTING.md](CONTRIBUTING.md) explains how to set up, where things are and what the checks run.

## Credits

The lessons build on other people's work. The practice exercises are adapted from the [Exercism](https://exercism.org) x86-64 assembly track. The rest draws on the Intel manuals, Félix Cloutier's instruction reference, the System V ABI, the Linux man pages, the GNU and NASM manuals, and books and course notes by many authors. [Credits](docs/credits.md) lists them all, and the last step of each lesson shows the ones it used.

## License

Copyright (C) 2026 Arthur Demacq Martins and the Ayra IDE contributors.

Ayra IDE, its documentation and the lesson text are under the [GNU GPL](LICENSE), version 3 or (at your option) any later version. If you distribute it, changed or not, you must offer the source under the same license. It comes without any warranty.

Programs you write with it are yours. The starter templates, the `io64` macros and the lesson code are under [0BSD](LICENSE-EXAMPLES), so you can use them anywhere without keeping a notice.

Some material keeps its own license: the Exercism exercises (MIT, with a notice in each lesson folder), and the instruction data in `internal/lang/gen/data` from Go's x86 tables (BSD) and Intel XED (Apache 2.0).
