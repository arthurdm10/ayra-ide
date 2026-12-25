Open explore.s from the Files tab, come back to the Learn tab, and keep explore.s as the active tab.

The program adds 0.1 and 0.2 and compares the sum with 0.3. Set a breakpoint with F9 on the line tagged @before-je and press F5 twice. Will the je be taken? Answer and press F10.

You can look at the numbers yourself. Open the SIMD tab under the registers and click the button that says Lane: f32 until it says Lane: f64. Find the row of xmm0. It is called YMM0 or ZMM0 if your processor has wider registers. Its first number is the sum.

Then set a breakpoint on the line tagged @flags, press F5 and answer the second question. Press F10 to see the flags.
