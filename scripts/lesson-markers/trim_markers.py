"""One-off: move words that both wordings of a marker share out of the marker.

    {{gas:Text after a # is a comment.}}{{nasm:Text after a ; is a comment.}}
 -> Text after a {{gas:#}}{{nasm:;}} is a comment.

Only runs of three or more shared words move, so a code token such as
[rip + numbers] is never split. A marker with nothing to move is unchanged,
so running it again is safe. From the repository root:

    python3 scripts/lesson-markers/trim_markers.py internal/tutorial/builtin
"""
import glob
import os
import re
import sys

PAIR = re.compile(r'(?s)\{\{gas:(.*?)\}\}\{\{nasm:(.*?)\}\}')
changed = 0
samples = []


def boundary(s, k):
    """True if position k of s lies between words."""
    return k == 0 or k == len(s) or s[k].isspace() or s[k - 1].isspace()


def trim(g, n, is_md):
    k = 0
    while k < min(len(g), len(n)) and g[k] == n[k]:
        k += 1
    while not (boundary(g, k) and boundary(n, k)):
        k -= 1
    if len(g[:k].split()) < 3:
        k = 0
    prefix, g, n = g[:k], g[k:], n[k:]

    j = 0
    while j < min(len(g), len(n)) and g[len(g) - 1 - j] == n[len(n) - 1 - j]:
        j += 1
    while not (boundary(g, len(g) - j) and boundary(n, len(n) - j)):
        j -= 1
    if len(g[len(g) - j:].split()) < 3:
        j = 0
    suffix, g, n = g[len(g) - j:], g[:len(g) - j], n[:len(n) - j]

    if is_md:
        # An added paragraph reads better as a paragraph of its own.
        if g == '' and n.endswith('\n\n'):
            n, suffix = n[:-2], '\n\n' + suffix
        if n == '' and g.endswith('\n\n'):
            g, suffix = g[:-2], '\n\n' + suffix
        if g == '' and n.startswith('\n\n'):
            n, prefix = n[2:], prefix + '\n\n'
        if n == '' and g.startswith('\n\n'):
            g, prefix = g[2:], prefix + '\n\n'
    return prefix + '{{gas:%s}}{{nasm:%s}}' % (g, n) + suffix


for path in sorted(glob.glob(os.path.join(sys.argv[1], '*', '*', '**', '*'), recursive=True)):
    if not (path.endswith('.md') or path.endswith('lesson.json')):
        continue
    text = open(path).read()

    def repl(m):
        global changed
        out = trim(m.group(1), m.group(2), path.endswith('.md'))
        if out != m.group(0):
            changed += 1
            if len(samples) < 400:
                samples.append((m.group(0), out))
        return out

    new = PAIR.sub(repl, text)
    if new != text:
        open(path, 'w').write(new)

print('markers changed:', changed)
for before, after in samples:
    print('-', before.replace('\n', '\\n')[:230])
    print('+', after.replace('\n', '\\n')[:230])
