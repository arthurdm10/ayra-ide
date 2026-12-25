A function may call itself. The processor does not treat that call differently: it pushes a return address and jumps. What makes it work is that every call has its own part of the stack.

The function sum_to in explore.s adds the numbers from n down to 0:

```c
long sum_to(long n) {
    if (n == 0) return 0;
    return sum_to(n - 1) + n;
}
```

After sum_to(n - 1) comes back, n is still needed. The inner call has used rdi for its own n by then, so each call pushes its n before it goes on. With 3 as the argument, the stack looks like this at the deepest point:

```text
rsp       n = 0
rsp + 8   return address
rsp + 16  n = 1
rsp + 24  return address
rsp + 32  n = 2
rsp + 40  return address
rsp + 48  n = 3
rsp + 56  return address
```

There has to be a case that returns without another call. Here it is n = 0. Without one the calls go on until the stack is full, which takes about half a million of them at 16 bytes each, and the program dies with SIGSEGV.
