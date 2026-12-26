The program now prints the first 64 bytes and stops in the middle of a line. Finish print_file:

```c
long print_file(char *path) {
    long fd = open(path, 0);
    if (fd < 0)
        return fd;
    long total = 0;
    long n;
    while ((n = read(fd, buffer,
                     64)) > 0) {
        write(1, buffer, n);
        total += n;
    }
    close(fd);
    return total;
}
```

The loop is the one from "Reading input" with another descriptor. The descriptor is in rbx and the total in r12, and both are saved already.

The program calls your function a second time with winter.txt, which does not exist. Then it opens one more file and prints the number it gets.

Press Run and look at the last three lines:

```text
result: 129
result: -2
next descriptor: 3
```

A second result of 0 means that the function went on after open had failed. A next descriptor of 4 means that the file was not closed. If the first result is wrong, look at what close did to rax.

When the lines are right, press Run Tests.

What you learned: open gives you a descriptor, which read, write and close take in rdi. A negative result means that open failed, so check it before you go on. Close what you opened.
