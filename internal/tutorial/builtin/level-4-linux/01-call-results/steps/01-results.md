A system call can fail. The disk may be full, a file may not exist, or the program may have passed a bad address. Linux does not stop the program when that happens. It puts a result in rax and carries on, so a program that never looks at rax does not find out.

For write, a result of 0 or more is the number of bytes written. A failed call returns a negative number, and the number says why. These are three common ones:

```text
-2   ENOENT  no such file
-9   EBADF   bad descriptor
-14  EFAULT  bad address
```

The names come from C, where a failed function returns -1 and leaves the positive number in a variable called errno. In assembly you get the number directly.

The descriptor is the number in rdi that tells write where to send the bytes. Every program normally starts with three of them open:

```text
0  standard input
1  standard output
2  standard error, for messages
```

A number that nothing is open under is a bad descriptor.
