Go back to main.s. The function order_price charges 9 for each ticket and adds the delivery:

```c
long order_price(long tickets,
                 long delivery)
{
    long price = tickets * 9;
    return price + delivery;
}
```

Twelve tickets with 5 for delivery should cost 113. Press Run (Ctrl+F5) and the program dies before it prints anything. The console only reports exit code -1.

Make main.s the active tab and press F5 twice. The debugger stops on the first line of order_price with SIGSEGV, the signal for a memory access that is not allowed. The console calls it a null pointer dereference at 0x6c, because a bad address this close to 0 usually comes from a pointer that was never set.

Here it has another origin. 0x6c is 108 in decimal, and 108 is 12 times 9. The arithmetic was right, but then the mov used the price as an address and tried to load 8 bytes from it.

Change the instruction. To check it, set a breakpoint on the ret tagged @price-done, debug again, and look at rax there. It should be 113, or 0x71.
