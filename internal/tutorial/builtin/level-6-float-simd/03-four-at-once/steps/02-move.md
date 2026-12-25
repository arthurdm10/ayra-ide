Four sums are often not what you want in the end. To add up the lanes of one register, you have to move them first. pshufd does that. It copies four lanes into another register, in an order that you choose:

```text
pshufd xmm2, xmm0, 0x4E
0x4E = 01 00 11 10
lane    3  2  1  0
```

Each pair of bits is the number of a source lane. The pair for lane 0 is on the right.

Open explore.s from the Files tab, come back to the Learn tab, and keep explore.s as the active tab. Set breakpoints with F9 on the lines tagged @add and @swap, and press F5 twice. Answer the first question, press F5, answer the second and press F10.

The SIMD tab under the registers shows the lanes. Click the button that says Lane: f32 until it says Lane: i32. The tab starts with lane 0 on the left. If the rows are called YMM or ZMM, your processor has wider registers, and the first four numbers are the xmm register.
