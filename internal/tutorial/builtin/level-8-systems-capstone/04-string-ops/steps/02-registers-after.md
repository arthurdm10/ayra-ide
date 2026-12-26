Click Open explore.s above (or switch to its tab) and keep explore.s as the active tab. It copies the word stack, five letters, to target and then writes three minus signs.

Set breakpoints with F9 on the lines tagged @copy, @copied, @filled and @compare. Do not put one on a rep line for now. Press F5 until you are on @copy, and answer the question.

Then press F10 slowly and watch rcx, rsi and rdi. The debugger stops after every repetition, so F10 on rep movsb leaves you on the same line until all the bytes are copied. F11 does the same here. To go on faster, press F5.

There are two more questions, at @copied and at @filled. In the second one rcx is 0 when rep stosb starts.
