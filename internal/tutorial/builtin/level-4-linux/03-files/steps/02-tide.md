Open explore.s from the Files tab, come back to the Learn tab, and keep explore.s as the active tab. It reads tide.txt, which has 21 bytes.

Press F5, then F10 until the syscall tagged @open. A program starts with descriptors 0, 1 and 2 in use, and nothing else has been opened. Answer the first question.

The program then reads with a buffer of 64 bytes. The whole file fits, so the first read returns 21.

Press F10 until the line tagged @read-again. It asks for 64 bytes once more, from the same descriptor.
