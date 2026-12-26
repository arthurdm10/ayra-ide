You know which register is wrong at the crash. Now find the instruction that made it wrong.

Keep your eyes on that register and press ←Step (Alt+F11). The first press takes back the failed attempt and stays on the same line. Go on, one press at a time, until the register holds a sensible value again.

If ←Step never leaves the line, Rec was clicked too late or not at all. Press Ctrl+Shift+F5, click Rec, press F5 and type the orders again.

Stop there. The highlighted line has just been undone, so it is the one that changed the register. To see it happen, press F10 once, and then ←Step to take it back. You can do this as often as you like.

If you went too far, press F5. The program runs forward through the log to the line of the crash, and you can start again from there. If the session has ended, press F5, click Rec, press F5 and type the two orders again.

Now ask why that line changes the register. Hover over the instruction to read what it does, and compare that with what the function still needs afterwards. Then change the program so that the value survives.

Press Run Tests. All eight tests should pass.

What you learned: a crash shows where a bad value was used, which can be far from where it was made. Turn on Rec before the crash, then step backward and watch the bad value until it turns good again. The line you stop on is the one to question.
