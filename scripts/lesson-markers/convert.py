"""One-off: turn each lesson's nasm.json swaps into markers and tagged fences.

Every lesson on main is converted, and the loader no longer reads nasm.json.
This stays for a lesson still written the old way, on a branch cut before the
conversion: it has a nasm.json swap list next to its lesson.json. Lessons
without that file are left alone.

Run from the repository root, then remove each converted nasm.json:

    python3 scripts/lesson-markers/convert.py internal/tutorial/builtin
    python3 scripts/lesson-markers/trim_markers.py internal/tutorial/builtin

A PROBLEM line names what could not be converted, such as a swap that crosses
a code fence. Restore that lesson with git, split the swap in its nasm.json by
hand, and run again.

The 48 lessons were checked by comparing the TestDumpLessonText output before
and after, with a loader that read both forms. a2fbd48 is the last commit
that has one.
"""
import glob
import json
import os
import re
import sys

root = sys.argv[1]
JSON_KEYS = ('title', 'label', 'expr', 'prompt', 'explain')
stats = {'markers': 0, 'pairs': 0, 'lessons': 0, 'sources': 0}
problems = []


def esc_json(s):
    return json.dumps(s, ensure_ascii=False)[1:-1]


def markerize(text, swaps, used, esc=lambda s: s):
    """Replace each swap's old text by a marker, never inside an earlier marker."""
    parts = [(False, text)]
    for k, (a, b) in enumerate(swaps):
        a, b = esc(a), esc(b)
        out = []
        for is_marker, t in parts:
            if is_marker or a not in t:
                out.append((is_marker, t))
                continue
            used.add(k)
            for j, piece in enumerate(t.split(a)):
                if j:
                    out.append((True, '{{gas:%s}}{{nasm:%s}}' % (a, b)))
                    stats['markers'] += 1
                if piece:
                    out.append((False, piece))
        parts = out
    return ''.join(t for _, t in parts)


def convert_page(path, swaps, used):
    lines = open(path).read().split('\n')
    out, prose, i = [], [], 0

    def flush():
        if prose:
            out.append(markerize('\n'.join(prose), swaps, used))
            prose.clear()

    while i < len(lines):
        line = lines[i]
        if not line.strip().startswith('```'):
            prose.append(line)
            i += 1
            continue
        flush()
        j = i + 1
        while j < len(lines) and not lines[j].strip().startswith('```'):
            j += 1
        assert j < len(lines), 'unclosed fence in ' + path
        body = '\n'.join(lines[i + 1:j]) + '\n'
        nasm = body
        for k, (a, b) in enumerate(swaps):
            if a in nasm:
                used.add(k)
                nasm = nasm.replace(a, b)
        if nasm == body:
            out.append('\n'.join(lines[i:j + 1]))
        else:
            assert len(line.strip().split()) == 1, 'fence already tagged in ' + path
            stats['pairs'] += 1
            out.append(line + ' gas\n' + body + lines[j] + '\n\n' + line + ' nasm\n' + nasm + lines[j])
        i = j + 1
    flush()
    open(path, 'w').write('\n'.join(out))


def convert_json(path, swaps, used, sources):
    text = open(path).read()
    start = text.index('\n  "steps": [')
    end = text.rindex('\n  "sources": [')
    assert start < end, path
    lines = text[start:end].split('\n')
    in_hints = False
    for n, line in enumerate(lines):
        s = line.strip()
        key = re.match(r'"(\w+)":', s)
        eligible = in_hints and s.startswith('"') and not key
        if key and key.group(1) == 'hints':
            in_hints = not s.rstrip(',').endswith(']')
            eligible = True
        elif in_hints and s.rstrip(',') == ']':
            in_hints = False
        elif key and key.group(1) in JSON_KEYS:
            eligible = True
        if eligible:
            lines[n] = markerize(line, swaps, used, esc_json)
    text = text[:start] + '\n'.join(lines) + text[end:]
    if sources:
        tail = '\n  ]\n}\n'
        assert text.endswith(tail), path
        blocks = []
        for src in sources:
            src = dict(src, syntax='nasm')
            body = json.dumps(src, indent=2, ensure_ascii=False)
            blocks.append('\n'.join('    ' + l for l in body.split('\n')))
            stats['sources'] += 1
        text = text[:-len(tail)] + ',\n' + ',\n'.join(blocks) + tail
    open(path, 'w').write(text)

    # Markers may only sit in the strings the loader renders.
    lesson = json.loads(text)
    assert list(lesson)[-1] == 'sources', path

    def check(value, where, allowed):
        if isinstance(value, dict):
            for k, v in value.items():
                check(v, where + '.' + k, allowed)
        elif isinstance(value, list):
            for v in value:
                check(v, where, allowed)
        elif isinstance(value, str) and ('{{' in value or '}}' in value) and where not in allowed:
            problems.append('%s: marker in %s' % (path, where))

    allowed = {'.steps.title', '.steps.hints', '.steps.objectives.label'} | {
        '.steps.objectives.check.' + k for k in ('expr', 'prompt', 'explain')}
    check(lesson, '', allowed)


for nj in sorted(glob.glob(os.path.join(root, '*', '*', 'nasm.json'))):
    d = os.path.dirname(nj)
    data = json.load(open(nj))
    nasm_names = [f for f in os.listdir(os.path.join(d, 'nasm')) if os.path.isfile(os.path.join(d, 'nasm', f))]
    renamed = {}
    for f in os.listdir(os.path.join(d, 'gas')):
        partners = [n for n in nasm_names if f.endswith('.s') and os.path.splitext(n)[0] == f[:-2]]
        if len(partners) == 1:
            renamed[f] = partners[0]
    swaps = []
    for a, b in data.get('replace', []):
        if a in renamed:
            if b != renamed[a]:
                problems.append('%s: %s -> %s, but the loader gives %s' % (nj, a, b, renamed[a]))
            continue
        swaps.append((a, b))
    used = set()
    lesson = json.load(open(os.path.join(d, 'lesson.json')))
    for page in sorted({s['body_file'] for s in lesson['steps']}):
        convert_page(os.path.join(d, page), swaps, used)
    convert_json(os.path.join(d, 'lesson.json'), swaps, used, data.get('sources', []))
    for k, (a, b) in enumerate(swaps):
        if k not in used:
            problems.append('%s: swap not placed: %r -> %r' % (nj, a[:60], b[:60]))
    stats['lessons'] += 1

print(stats)
for p in problems:
    print('PROBLEM', p)
