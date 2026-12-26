Click Open explore.s above (or switch to its tab) and keep explore.s as the active tab. It copies the word stack, five letters, to target and then fills the three bytes after them with a minus sign.

Set breakpoints with F9 on the lines tagged @copy, @copied, @filled and @compare. Do not put one on a rep line for now. Press F5 until you are on @copy, and answer the question.

Then press F10 slowly and watch rcx, rsi and rdi. The debugger stops after every repetition, so the first F10 on rep movsb leaves you on the same line with 4 in rcx. It takes five presses to get past it. F11 does the same here. To go on faster, press F5.

rdi is not back at target when the copy is done. It is on the byte after the last one written. That is why the program can go on with rep stosb and does not load rdi again.

Answer the questions at @copied and at @filled. In the second one rcx is 0 when rep stosb starts.
