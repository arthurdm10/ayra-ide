Memory has no rows and columns. A grid is stored as one long array, usually row by row, and the program works out where a cell is. The grid in main.s has 3 rows of 5 cells, one byte each:

```text
column   0   1   2   3   4
row 0   10  11  12  13  14
row 1   20  21  22  23  24
row 2   30  31  32  33  34
```

To reach a cell you skip the full rows above it, 5 cells for each, then go along the row:

```c
long cell(
    const unsigned char *grid,
    long row, long column)
{
    return grid[row*5 + column];
}
```

Write cell. A lea can do the multiplication by 5. The cell is a single unsigned byte, so load it with movzx.

The program asks for row 1, column 2, and then for row 2, column 0. Press Run and compare the last two lines with these:

```text
22 and 30  correct
31 and 12  row, column swapped
13 and 12  row not times 5
```

If you get two very large numbers, the load read more than one cell. When all three lines are right, press Run Tests.

What you learned: lea works out an address expression and stores the result without reading memory. That makes it a handy way to add and multiply by small numbers, and it leaves the flags alone.
