# Binary analysis

While no debug session is active, the **Disasm** inspector tab shows a static disassembly made with `objdump` (binutils). Nothing is run. During a session the tab shows the live GDB window instead.

## What is listed

* **Your build:** every successful build is listed, in the syntax of the source.
* **An opened binary:** any ELF file, in Intel syntax by default. Run **Open Binary…** from the Command Palette and type its path, pick it in the file tree, or start with `asm-ide /bin/ls`. It stays listed, whatever you build, until `✕` or **Close Binary**.

A row shows the address, the instruction, the symbol an operand refers to and the opcode bytes, with a label on its own line above the instruction it names. Click a row to select it (`›`). The **Flavor** button switches between Intel and AT&T. **Copy Inspector Panel as Text** copies up to 10,000 instructions around the selection, or around the first visible row when nothing is selected.

Scripts can get the same listing with [`--disasm`](headless.md#--disasm-file).

## Partial listings

A large program prints hundreds of megabytes of disassembly. `objdump` output is read up to 32 MiB (about 500,000 instructions), and the header then says `partial`: the listing stops there, not the program.

## What linear disassembly gets wrong

`objdump` decodes each code section from start to end, one instruction after another. It does not follow jumps, so:

* data placed in a code section (strings, jump tables, constants) is shown as instructions, often nonsensical ones, and the decoding can stay misaligned for a few instructions after it;
* code that jumps into the middle of an instruction is shown as the outer instruction only;
* in a stripped file there are few or no labels, and addresses may be named after the nearest dynamic symbol, which says nothing about the code there;
* in an object file (`.o`) every section starts at address 0, and call targets are not filled in yet: the symbol column names them.
