Open explore.s from the Files tab, come back to the Learn tab, and keep explore.s as the active tab. Press F5. The debugger stops in main.

Press F10 until you are on the sub. rcx now holds rsp modulo 16, which is 8, as the last page said. Answer the first question and press F10.

The other question is about strlen. It counts the characters of a string up to the zero, as your loop did in "Text ends with a zero". The string is "Lisbon". F10 runs the whole function as one step.
