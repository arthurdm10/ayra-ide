Press F5 to start the debugger, then F10 three times. You are paused on the first call max3, and the three scores are already in rdi, rsi and rdx. Note the value of rsp and answer the prompt.

Now press F11. F10 would run the whole function as one step, while F11 goes inside it. You land on the first instruction of max3, and two registers have changed: rip, because you jumped, and rsp, which is 8 lower because call pushed 8 bytes.

Look at the top slot in the Stack panel:

```text
rsp      return address
rsp + 8  what was on top before
```

The slot is on the stack, but the address in it points into your code, at the mov after call max3. Press Ctrl+Alt+D and find the same address in the Disassembly tab. It belongs to the instruction after the call.

Every function starts out like this, with the return address at the top of the stack. If the function pushes something, it has to pop it again before ret, because ret does not check what it pops.

Press F10 twice, once for the mov in the stub and once for ret. You are back in _start on the line after the call, and rsp has its old value again.
