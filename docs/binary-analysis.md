# Binary analysis

While no debug session is active, the **Disasm** inspector tab shows a static disassembly made with `objdump` (binutils). Nothing is run. During a session the tab shows the live GDB window instead.

## What is listed

* **Your build:** every successful build is listed, in the syntax of the source.
* **An opened binary:** any ELF file, in Intel syntax by default. Run **Open Binary…** from the Command Palette and type its path, pick it in the file tree, or start with `asm-ide /bin/ls`. It stays listed, whatever you build, until `✕` or **Close Binary**.

A row shows the address, the instruction, the symbol an operand refers to and the opcode bytes, with a label on its own line above the instruction it names. Click a row to select it (`›`); `→` at its end follows it. The **Flavor** button switches between Intel and AT&T. **Copy Inspector Panel as Text** copies up to 10,000 instructions around the selection, or around the first visible row when nothing is selected.

Scripts can get the same listing with [`--disasm`](headless.md#--disasm-file).

## Navigation

| Action | How |
| --- | --- |
| Go to a symbol or address | `Ctrl+G`, type it in the field, `Enter` |
| Move the selection | `Up` / `Down` while the panel has focus |
| Follow the selected instruction | `Enter`, or `→` on its row |
| Return, and undo that | `Alt+Left` / `Alt+Right`, or **Back** / **Forward** |

The field takes a symbol (`main`), a symbol plus an offset (`main+0x10`) or a hexadecimal address (`0x401000`, `401000h`, `401000`). Offsets are hexadecimal too. A symbol wins over a number: with a symbol `add`, type `0xadd` for the address. An address inside an instruction selects that instruction and says so in the console. Symbols that `objdump` invents, such as `puts@plt`, are not in the file's symbol table and cannot be typed; follow a call to them instead.

Following goes to the branch or call target, else to the address `objdump` notes beside the instruction, else to the symbol it names. A data address has no instruction, and the status line says which section holds it.

The history keeps 100 places, survives a change of flavor and is cleared by another file or a new build. In an object file, an address is looked up in the section of the selected instruction.

## Partial listings

A large program prints hundreds of megabytes of disassembly. `objdump` output is read up to 32 MiB (about 500,000 instructions), and the header then says `partial`: the listing stops there, not the program. Its last row, **Continue from 0x…**, loads what follows, and going to any address in a code section loads the part that holds it, starting at the enclosing symbol when that is less than 1 MiB before.

A part that starts at a typed address with no symbol there is marked `unverified alignment`: decoding may begin in the middle of an instruction, so its first lines can be wrong. Parts that start at a section or segment, at a symbol, at the entry point, or where a verified part ended are not marked.

## What linear disassembly gets wrong

`objdump` decodes each code section from start to end, one instruction after another. It does not follow jumps, so:

* data placed in a code section (strings, jump tables, constants) is shown as instructions, often nonsensical ones, and the decoding can stay misaligned for a few instructions after it;
* code that jumps into the middle of an instruction is shown as the outer instruction only;
* in a stripped file there are few or no labels, and addresses may be named after the nearest dynamic symbol, which says nothing about the code there;
* in an object file (`.o`) every section starts at address 0, and call targets are not filled in yet: the symbol column names them.
