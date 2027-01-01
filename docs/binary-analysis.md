# Binary analysis

While no debug session is active, the **Disassembly** tab shows a static disassembly made with `objdump` (binutils). Listing a file only reads it: nothing is run until you choose [Debug Binary](#debug-binary) and agree. During a session of your source the tab shows the live GDB window instead.

## The Disassembly tab

The tab comes after your source tabs. The **Binary** icon on the left Activity Rail or `Ctrl+Alt+D` opens it, and so does opening a binary or a command that shows something in it, such as **Show Control-Flow Graph**. Its close icon and `Ctrl+W` close it and keep the binary open. **Copy** is at the end of the tab strip.

Instructions of x86 files have the [syntax colors](theming.md#syntax-x86-64) of the theme, in the listing and in the graph. The current instruction of a debug session is plain, so that it stays readable on its highlight.

While browsing a static binary with no debug session active, the right-hand dock switches to **Binary Context** (**Overview**, **Symbols**, and **XREFs**) instead of showing zeroed registers. Click **CPU Inspector** (or use a CPU panel shortcut) to switch back, and **Binary Context** to return. Starting a debug session automatically restores the CPU Inspector.

Selecting a source tab, opening a file, following a definition or reaching a [lesson](tutorials.md) step about the editor in the Learn tab brings the source to the front and leaves the Disassembly tab open. A debugger stop does not. See [shortcuts.md](shortcuts.md#in-the-disassembly-tab) for the keys.

## What is listed

* **Your build:** every successful build is listed, in the syntax of the source until you choose a **Flavor**, which then applies to every listing.
* **An opened binary:** any ELF file, in Intel syntax by default. Click **Open Binary…** in the Disassembly tab (or run it from the Command Palette) and choose it in the system's file dialog, pick it in the file tree, or start with `ayra-ide /bin/ls`. It stays listed, whatever you build, until the close icon or **Close Binary**. The button is hidden while a binary is open; close it to open another that way. See [Choosing files and folders](configuration.md#choosing-files-and-folders) for what the dialog needs.

A row shows the address, the instruction, the symbol an operand refers to and the opcode bytes, with a label on its own line above the instruction it names. Click a row to select it (`›`); `→` at its end follows it. The **Flavor** button switches between Intel and AT&T. **Copy Inspector Panel as Text** copies up to 10,000 instructions around the selection, or around the first visible row when nothing is selected.

Scripts can get the same listing with [`--disasm`](headless.md#--disasm-file).

## Overview, Symbols and Strings

The strip in the header switches what the panel shows: **Listing · Graph · Overview · Symbols · Strings · References · Search** (inlined onto the file/action row on wide panes, and wrapped onto a scrollable row in narrow ones). It is there without a debug session and while you debug the opened binary, and any navigation (a click in these views, `Ctrl+G`, **Back**) returns to the listing, except that the [Graph](#control-flow-graph) view stays and follows.

**Overview** lists the type, architecture, entry point, linkage, interpreter, build ID, symbol table, needed libraries and four mitigations:

| Line | `on` / value means |
| --- | --- |
| PIE | the program can be loaded at any address |
| NX | the stack is not executable (a `PT_GNU_STACK` segment without the execute flag; `off` when there is no such segment) |
| RELRO | `none`: no such protection; `partial`: some tables become read-only after loading (`PT_GNU_RELRO`); `full`: symbols are also all bound at load |
| Stack canary | `__stack_chk_fail` is imported or defined; `unknown` when the file has no section headers to find it through |

A program you built here from assembly normally shows `Stack canary: off`: canaries are code a C compiler adds, and nothing adds them to hand-written instructions. `ld` also leaves PIE off unless asked. RELRO is usually `none` in a program built without libc, which has no such tables, and `partial` or `full` in one linked with it. An object file shows `n/a` for what the linker decides.

**Symbols** lists the symbols, then the imports; **Strings** lists runs of at least 4 printable ASCII characters (tab included) in loaded data sections. Type in **Filter** to keep the names or texts that contain it, ignoring case.

* A symbol goes to its address. A data symbol has no instruction, and the view says so. Neither has a `.equ` constant of an object file, which is a number rather than an address.
* An import goes to its first call or tail jump, else to the first instruction using its GOT slot. Object files have no jumps from import rows.
* A string goes to the first instruction that refers to its address, else the view says `no direct reference found`. Only the loaded part of a partial listing is searched, and object files have no resolved references.

The listing shows the first 32 bytes of a referenced string as `; "text"`.

At most 10,000 strings are kept, from the first 16 MiB of data, each cut at 256 bytes. A file without section headers has no symbols, imports or strings to list; calls through its GOT are still named, from the dynamic segment.

## References and search

**References** lists the instructions that call, jump or refer to the selected one, in listing order, each marked `call`, `jump` or `data`. Select an instruction, then switch to the view. A click goes to the reference, and **Back** returns.

* `call` and `jump` are direct branches. `data` is an address `objdump` notes beside an instruction: a RIP-relative load, store or `lea`, or a call or jump through a pointer stored there.
* Only RIP-relative data references are marked. In a program that is not position independent, `mov esi,0x403030` holds its address in an immediate and yields no reference.
* In an object file, references stay within a section, and calls the linker has yet to fill in are not listed.

**Search Disassembly…** (Command Palette) opens the **Search** view, which searches as you type. A click on a hit goes to it.

| Query | Matches |
| --- | --- |
| `call puts` | instructions containing `call`, then `puts`, ignoring case and spacing |
| `hex:0f 05` | instructions where these bytes start, possibly running into the next ones |
| `hex:b8 ?? 00` | the same, with `??` standing for any byte |

Text is matched against the instruction in the current flavor, not against the symbol or string shown beside it. At most 1,000 hits are shown. A query still shown when the listing changes is run again on the new one.

References and search cover the loaded instructions only: in a [partial listing](#partial-listings) the views say so.

## Control-flow graph

The **Graph** view, or **Show Control-Flow Graph** (Command Palette, `binary.graph`), draws the function around the selected instruction, or around the entry point when nothing is selected. A block is a run of instructions entered at the top and left at the bottom; it shows every instruction, cut at 56 characters. A block also starts where code may come in without an edge in the graph: where code outside it jumps, and at an address that a `lea` takes, that a `mov` or `push` holds as a number (programs that are not position independent, for code of the same file), or that a relocation names (x86-64 object files). Graphs need x86-64 or 32-bit x86 code; for other architectures the view says so.

| Mark | Means |
| --- | --- |
| `taken` (solid success edge, bordered pill) | the edge followed when the conditional jump at the end of the block is taken |
| `next` (dashed muted edge, bordered pill) | the edge followed when execution falls through |
| `loop` (thick solid warning edge, bordered pill) | an edge back to an earlier block |
| no word (thin solid muted edge) | an unconditional jump forward |
| `›`, thicker border | the selected instruction and its block |
| `via indirect jump` | a block that no edge reaches |
| last line of a block | why control leaves the graph there: `returns`, `exits the program`, `continues in <name>` (another function, also reached through the PLT or a named GOT slot), and so on |

Scroll with the wheel (`Shift`+wheel sideways) or drag. With the canvas focused, `PgUp` / `PgDn` scroll by a canvas height, `Home` / `End` go to the top and bottom, and `Left` / `Right` scroll by a canvas width. **−**, **+**, and **Fit** zoom from 25% to 150% with a live percentage readout between **−** and **+** (inlined onto the navigation row on wide panes); below 50% a block shows only its address. Graphs with more than 12 blocks show an interactive corner minimap for clicking or dragging to pan. For more room, [open the panel in main](#in-the-main-panel).

Click a line, or move with `Up` / `Down`, to select it. `Enter` follows a call or jump: following a call shows the called function's graph, and `Alt+Left` returns. The other way up the call tree is **called from N places**, which opens **References** for the function's first instruction. `Tab` leaves the graph, and `Escape` returns to the listing at the same instruction. The listing is the text form of the graph.

### How functions are found

A function starts at the entry point, at a function symbol, at a name declared `.globl` / `global`, at an address listed in the unwind information (`.eh_frame`, which survives stripping), at the start of a code section, and at the target of a `call`, except one to the next instruction, which only reads the address. A plain label does not start one: hand-written code uses them inside functions. In a stripped program built with glibc on x86-64 or 32-bit x86, or with musl on x86-64 (not static PIE), `main` is inferred from the address the startup code passes to `__libc_start_main`; it is named `main (inferred)`, and `Ctrl+G` `main` finds it.

### Switch tables

A jump through a `switch` table gets an edge to each case when the code has a shape that gcc or clang gives it, with or without optimization:

* the index is compared with a constant, and `ja` or a similar jump leads away when it is too large. The index may be a part of a register, a copy, or a value in memory;
* the jump goes through 8-byte addresses, as in `jmp [reg*8+table]` (4-byte ones in 32-bit programs), or through 4-byte offsets that are added to the table's address (PIE programs and libraries). The table's address may be set before a loop.

Every entry must be an instruction of the same function or of its `.cold` part, in a table in read-only data, and nothing may jump in between the check and the jump. Otherwise the jump stays unknown.

In an x86-64 object file, the table's address and its entries are relocations, and the same rules apply to what they name; every entry must be relocated and stay in the function's own section, or lie in its `.cold` part, which is in another section there. Such a case gets no edge: the jump's block says `continues in <name>.cold`.

The jump also stays unknown in a 32-bit object file, in 32-bit position-independent code, in a function whose extent is not known, for a `.cold` case of a stripped program, and when only a mask such as `and eax, 15` limits the index: the table can be shorter than the mask allows.

### What the graph cannot show

* Where an indirect jump goes, other than a `switch` table as described below: the block says `indirect jump: targets unknown`. The case blocks appear, marked `via indirect jump` and without an edge from the jump, only when the function's extent is known (a sized symbol or unwind information).
* An exit system call whose number is not the same constant on every way there. The number is not carried past a place where the listing shows another way in. `eax` is followed from block to block only when every way into the blocks is known: not in a graph with an unresolved indirect jump, a partial graph, one that does not start at a function, or one of an object file whose code is entered from another section or whose `switch` has a `.cold` case. An address that only data holds, or that a 32-bit object file takes, is not seen.
* Calls that never return, other than `exit`, `_exit`, `_Exit`, `quick_exit`, `abort`, `__stack_chk_fail`, `__assert_fail`, `__cxa_throw` and `_Unwind_Resume`: the graph goes on after them.
* Code outside the loaded part of a [partial listing](#partial-listings). The header says `partial`, as it does for a function of more than 5,000 blocks.

## Navigation

| Action | How |
| --- | --- |
| Go to a symbol or address | `Ctrl+G`, type it in the field, `Enter` |
| Move the selection | `Up` / `Down` while the listing or graph has focus |
| Follow the selected instruction | `Enter`, or `→` on its row |
| Return, and undo that | `Alt+Left` / `Alt+Right`, or **Back** / **Forward** |

The field takes a symbol (`main`), a symbol plus an offset (`main+0x10`) or a hexadecimal address (`0x401000`, `401000h`, `401000`). Offsets are hexadecimal too. A symbol wins over a number: with a symbol `add`, type `0xadd` for the address. An address inside an instruction selects that instruction and says so in the console. Symbols that `objdump` invents, such as `puts@plt`, are not in the file's symbol table and cannot be typed; follow a call to them instead.

Following goes to the branch or call target, else to the address `objdump` notes beside the instruction, else to the symbol it names. A data address has no instruction, and the status line says which section holds it.

The history keeps 100 places, survives a change of flavor and is cleared by another file or a new build. In an object file, an address is looked up in the section of the selected instruction. A reference that names only a section, when several have that name, is not followed.

## Partial listings

A large program prints hundreds of megabytes of disassembly. `objdump` output is read up to 32 MiB (about 500,000 instructions), and the header then says `partial`: the listing stops there, not the program. Its last row, **Continue from 0x…**, loads what follows, and going to any address in a code section loads the part that holds it, starting at the enclosing symbol when that is less than 1 MiB before. When there is code before the first row, **Show earlier code…** above the listing loads a part that starts up to 512 KiB further back, and keeps your place. In an object file a part never leaves its section: go to a symbol of another section to list that one.

A part that starts at a typed address with no symbol there is marked `unverified alignment`: decoding may begin in the middle of an instruction, so its first lines can be wrong. Parts that start at a section or segment, at a symbol, at the entry point, or where a verified part ended are not marked.

## What linear disassembly gets wrong

`objdump` decodes each code section from start to end, one instruction after another. It does not follow jumps, so:

* data placed in a code section (strings, jump tables, constants) is shown as instructions, often nonsensical ones, and the decoding can stay misaligned for a few instructions after it;
* code that jumps into the middle of an instruction is shown as the outer instruction only;
* in a stripped file there are few or no labels, and addresses may be named after the nearest dynamic symbol, which says nothing about the code there;
* in an object file (`.o`) every section starts at address 0, and call targets are not filled in yet: the symbol column names them, as a symbol or as a section and an offset (`.data+0x8`).

## Debug Binary

**Debug Binary** under the listing's header (or in the Command Palette, `binary.debug`) runs the opened file under GDB.

> **Debugging executes the program with your permissions. Ayra IDE does not sandbox it.** Run a file you do not trust only inside a disposable virtual machine.

The first time for a file, and again after its size or modification time changes, Ayra IDE asks before running it. **Cancel** has the focus, `Escape` cancels, and only **Run** starts the program. After **Run** it does not ask about that file again until you quit or the file changes; cancelling is not remembered.

It works for x86-64 executables and position-independent executables with execute permission, stripped or not. Object files, shared libraries, core files and other architectures are refused with the reason, and a missing execute permission is reported, never changed for you. The program runs in its own directory, and the file is never modified or deleted. A dynamically linked program stops first at its entry point, not in the loader.

### Program arguments

Type the program's command-line arguments in the **Program arguments** field beside **Debug Binary**, for example `-n 3 "my file.txt"`. Spaces separate them, and quotes and backslashes work as in `sh`:

* single or double quotes keep spaces inside one argument, and `""` is an empty argument;
* a backslash makes the next character ordinary. Inside double quotes it does so only before `"`, `\`, `$` and `` ` ``, and inside single quotes it is an ordinary character itself;
* a quote that is not closed is reported, and the program does not start.

Nothing else of a shell applies: variables, `*` and `~` are passed as typed, and `<`, `>`, `|` and `;` do not redirect or separate anything. For input, use the **Program Input** row [under the Console](debugging.md#program-arguments-input-and-the-gdb-console).

The arguments are kept for each file until you quit, and are not saved. The button, the command and Restart all use them. A change made while the program runs applies the next time it starts.

### During the session

While the session is paused:

* an arrow marks the current instruction, and the listing and the [graph](#control-flow-graph) follow it, without adding to **Back** / **Forward**;
* `|→` on a row sets the next instruction, and `→|` runs to the row;
* outside the file (a shared library, the loader) the tab shows the live GDB window, headed `Outside <name>`. The listing returns with the program. When you close the listing, open another file, or the file is rebuilt during the session and listed again, the tab shows the live window too, headed `<name> is not in the static listing`: that listing does not describe the running program.

The first column of each row of an opened binary sets and clears a breakpoint (`●`), also while idle. A hollow ring shows where one can go, on the selected row and on the row whose first column is under the pointer. Setting one needs a listing that starts on a known instruction boundary (not one marked `unverified alignment`). Breakpoints are kept when you move around the file and dropped when it changes. Your own builds use breakpoints in the source editor instead.

`F5` still starts your source. Restart restarts the binary while its session is active. Code that modifies itself is not followed: the listing shows the file as it is on disk.

