# Boot sectors and kernels

Ayra can build a program that runs without an operating system, boot it in [QEMU](https://www.qemu.org) and debug it from its first instruction, through 16, 32 and 64-bit code.

## Requirements

`qemu-system-x86_64` has to be on `PATH`, besides the usual tools. The package is `qemu-system-x86` on Debian and Ubuntu, `qemu-system-x86-core` on Fedora, and `qemu-system-x86` on Arch Linux. `./ayra-ide --doctor` shows whether Ayra finds it. `make qemu-test` covers QEMU 6.2 to 11.1.

## The setting

Put one line in the project's [`.ayra.json`](configuration.md#project-configuration-ayrajson):

```json
{ "machine": "boot-sector" }
```

| Value | What is built | How it starts |
|---|---|---|
| `"boot-sector"` | A disk image, linked at `0x7c00` | The BIOS loads the first 512 bytes and jumps to them, in 16-bit real mode |
| `"kernel"` | An ELF file, linked at 1 MiB | QEMU loads it and jumps to the address in its PVH note, in 32-bit protected mode |

**Run** and **Debug** then boot the program. Scratch tabs are not part of a project and stay ordinary programs. `args`, `link_libc` and the program input of the debugger have no meaning here. If your `extra_link_flags` name a linker script of your own (`"-T", "kernel.ld"`), it is used instead of Ayra's.

## A boot sector

This one loads the sector after it, prints the text there and ends QEMU. With GAS:

```asm gas boot-sector
.code16
.globl _start
_start:
    xor %ax, %ax
    mov %ax, %ds
    mov %ax, %es
    mov %ax, %ss
    mov $0x7c00, %sp
    mov $0x0201, %ax        # read one sector
    mov $0x0002, %cx        # cylinder 0, sector 2
    mov $0, %dh             # head 0; the BIOS left the drive in dl
    mov $0x7e00, %bx
    int $0x13
    jc hang
    mov $message, %si
next:
    lodsb
    test %al, %al
    jz done
    mov $0x0e, %ah          # print the character in al
    int $0x10
    jmp next
done:
    hlt                     # a timer tick, for the BIOS to send the last characters
    mov $16, %al
    out %al, $0xf4          # end QEMU
hang:
    hlt
    jmp hang

.org 510
.word 0xaa55
message: .asciz "Loaded from sector 2\r\n"
```

With NASM:

```asm nasm boot-sector
bits 16
global _start
_start:
    xor ax, ax
    mov ds, ax
    mov es, ax
    mov ss, ax
    mov sp, 0x7c00
    mov ax, 0x0201          ; read one sector
    mov cx, 0x0002          ; cylinder 0, sector 2
    mov dh, 0               ; head 0; the BIOS left the drive in dl
    mov bx, 0x7e00
    int 0x13
    jc hang
    mov si, message
next:
    lodsb
    test al, al
    jz done
    mov ah, 0x0e            ; print the character in al
    int 0x10
    jmp next
done:
    hlt                     ; a timer tick, for the BIOS to send the last characters
    mov al, 16
    out 0xf4, al            ; end QEMU
hang:
    hlt
    jmp hang

times 510-($-$$) db 0
dw 0xaa55
message: db "Loaded from sector 2", 13, 10, 0
```

- **Leave out `org 0x7c00`.** Ayra links the program at that address. NASM cannot combine `org` with the debug information the editor needs, and the build log says so.
- **The BIOS loads only 512 bytes**, which have to end in `55 AA`. Load the rest with `int 0x13`, as above. The build log says when a program is larger. The image is filled with zeros to the size of a 1.44 MB floppy, so reading past your program gives zeros.

## A kernel

QEMU finds the first instruction of a kernel through a PVH note. This kernel writes to the text screen and to the serial port. With GAS:

```asm gas kernel
.section .note.pvh, "a", @note
.long 4, 4, 18
.asciz "Xen"
.long _start

.text
.code32
.globl _start
_start:
    mov $stack_top, %esp
    movl $0x0f4b0f4f, 0xb8000   # "OK", white on black
    mov $0x3f8, %dx
    mov $'K', %al
    out %al, %dx
    mov $10, %al
    out %al, %dx
hang:
    hlt
    jmp hang

.bss
.skip 4096
stack_top:
```

With NASM:

```asm nasm kernel
section .note.pvh note alloc noexec nowrite align=4
    dd 4, 4, 18
    db "Xen", 0
    dd _start

section .text
bits 32
global _start
_start:
    mov esp, stack_top
    mov dword [0xb8000], 0x0f4b0f4f     ; "OK", white on black
    mov dx, 0x3f8
    mov al, 'K'
    out dx, al
    mov al, 10
    out dx, al
hang:
    hlt
    jmp hang

section .bss
    resb 4096
stack_top:
```

## Input and output

- **Console:** text printed with `int 0x10` and bytes written to the first serial port (`0x3f8`) appear in the Console. The BIOS holds back the last few characters until the next timer tick, so a program that ends QEMU right after `int 0x10` loses them: execute `hlt` first. What you type there arrives as keys of `int 0x16` and as serial input. Enter is sent as 13, as a keyboard does.
- **Screen tab:** **More → Screen** in the inspector, or **Focus Screen of the Machine** in the command palette, shows the 80×25 text screen at `0xB8000` as it was at the last stop. It has no colors and no graphics modes.

## Debugging

Debug stops at the first instruction of your program, after the BIOS. Breakpoints, conditions, watchpoints, stepping, Memory and editing registers work as for other programs, with these additions:

- Below the flags, the inspector shows the CPU mode, the CS and SS segments with their bases, and CR0, CR2, CR3, CR4 and EFER with the names of the bits that are set.
- The **Disassembly** follows the mode of the CPU.
- Addresses in the status bar, the Disassembly and breakpoints are linear: the base of CS is added. The **RIP** and **RSP** rows show what the registers hold, which is only an offset when the segment has a base.
- The Stack tab shows slots of 2, 4 or 8 bytes, as the mode pushes them.
- **Next** runs past `call`, `int` and repeated string instructions. **Step** on `int` goes into the BIOS. Set a breakpoint in your program and Continue to come back.
- **Pause** while the program waits for a key stops in the BIOS, and the status says so.
- **Step** on `hlt` with interrupts off waits until you press Pause, as the CPU would wait forever.

### When the machine ends

| What happened | What Ayra shows |
|---|---|
| A triple fault: an exception without a working handler | The session stays at the instruction that caused it, with the status **CPU reset (triple fault)**. Registers and memory can be read; restart to boot again. |
| `out` to port `0xf4` with the value *n* | The session ends with the QEMU exit status 2*n* + 1, so 16 gives 33. |
| Power-off, or a reset through the keyboard controller | The session ends with the status 0. |

Under **Run** every one of these ends QEMU. Debug shows where it happened.

## Limits

- There are no call frames, so the Stack tab has no labels and no slot can be guarded.
- Step Out, ABI checks, Continue until Call, and counted steps in the GDB console (`stepi 5`) work only in 64-bit code.
- Rec, Record and Replay, syscall catchpoints, testcases, `--headless` and `--grade` are for Linux programs and refuse a machine project.
- While CS has a base, a log message or trace breakpoint prints nothing. The Console says so once.
- Timer and keyboard interrupts do not arrive while you step. They do after Continue.
- While the machine runs, the GDB console accepts only `interrupt`. Breakpoints and watchpoints can change at any time: Ayra pauses the machine for a moment to set them. While a Step waits at a `hlt`, or a Step Out runs, a changed breakpoint waits for the next stop, and a new watchpoint is refused.
- `x/i` and `disassemble` in the GDB console decode all code as 64-bit. Use the Disassembly tab.
- Run has no time limit for a machine. A program that ends in `jmp` to itself keeps one processor core busy until you press Stop; `hlt` in the loop avoids that.
- The **Binary** view decodes all code as 64-bit.
- The machine has 128 MB of memory, one CPU and no network, and is emulated without KVM. `.ayra.json` cannot change QEMU's options.
