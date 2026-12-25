When a cell copies its DNA, mistakes happen. To see how many, put two strands next to each other and count the places where the letters differ:

```text
GAGCCTACTAACGGGAT
CATCGTAATGACGGCCT
^ ^ ^  ^ ^    ^^
```

There are 7 differences here. This number is called the Hamming distance.

Write distance in main.s. It gets the addresses of the strands in rdi and rsi and their lengths in rdx and rcx. Return the number of differences in rax. If the lengths are not equal, return -1.

Compare 16 letters at a time while there are 16 left, and the rest one by one. Neither address is a multiple of 16.

pcmpeqb finds the letters that are equal, and you want the others. You can turn the 16 bits of the mask around with xor, or count the equal ones and subtract.
