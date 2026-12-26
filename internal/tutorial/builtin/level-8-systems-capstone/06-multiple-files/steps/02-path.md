The line said `twice.inc`, but the file is `lib/twice.inc`. The project file `.ayra.json`, open now, says where else to look:

```text
"include_paths": ["lib"]
```

The assembler first looks in its current directory, which is the folder the IDE was started from and not your project. Then it looks in the folders the IDE passes to it with `-I`, in this order:

- the folder of the file being built,
- the project folder,
- each folder in `include_paths`, which must be inside the project folder,
- last, a folder of the IDE's own that holds `{{gas:io64.s}}{{nasm:io64.inc}}`.

That last one is what you have been using since `PRINT_DEC` first appeared. A file of your own with the same name would be found before it.

A name in an include line may also carry the folder. `main.{{gas:s}}{{nasm:asm}}` says `"lib/input.inc"`, which is found from the project folder. An include line inside a file in `lib` is not looked up beside that file: it goes through the same list.

Try it: change the line in `explore.s` to name `"lib/twice.inc"` and press Ctrl+F5. It still builds and ends with exit code 10. Change the line back.

Notice how the name `lib/twice.inc` ends. When a file with that ending is in front, Run, Debug and Run Tests build the entry file, here `main.s`, not that file alone. To build `explore.s` again, click its tab first.
