Now read the code around the instruction you jumped to. In the listing, a stripped file shows only addresses, so it helps to find out where the functions are.

Select an instruction and switch to the Graph view. It draws the function around your selection, with an arrow for each way a block can continue. A thicker arrow marked loop goes back to an earlier block. To see who calls the function, press called from 1 place at the top of the graph. In the listing, the References view does the same for any selected instruction.

Answer these questions, in this order:

```text
1 What does the function get
  in rdi and rsi?
2 Which lengths does it accept?
3 What happens to a byte before
  it is compared?
4 With what is it compared?
5 Which result means Open.?
```

For the first one, look at the instructions before the call. The system call read returns how many bytes it has read, and the newline from Enter is one of them.

You can also watch it work. Go back to Listing and click in the first column of the listing, next to the cmp in the loop that reads from memory, to set a breakpoint there. Press Debug Binary, and Run when Ayra IDE asks. This runs the file. You can say yes here because mystery only reads and prints. Be careful with files from strangers, because nothing isolates them from your own files.

The program stops at its first instruction. Press F5, type a line in Program Input under the Console, and press Enter. If the breakpoint is hit, look at rax and rcx in the Registers panel. If it is not hit, question 2 has the reason.

Try the string from the first step too. When you know what the program does to a byte, work backwards from the bytes it wants to the ones you have to type.
