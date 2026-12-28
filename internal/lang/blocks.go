package lang

import (
	"slices"
	"strings"
	"sync"
	"unicode/utf8"
)

// blockSize is the extent of a block: a run of whole lines that reads the same
// whatever stands before it. That is one line, or several that a block comment
// or a NASM '\' joins.
type blockSize struct{ bytes, runes, lines int }

func (s *blockSize) add(o blockSize) {
	s.bytes += o.bytes
	s.runes += o.runes
	s.lines += o.lines
}

// blockCache keeps what a read function says of each block of the last source,
// so that after an edit only the blocks that differ are read. The blocks but the
// last end with a line end, which their sizes count. The last one has none and
// can be empty, so there is always one. The zero value is ready to use.
type blockCache[F any] struct {
	text  string
	rules dialect
	sizes []blockSize
	facts []F // one per block
	cut   []F // the facts that the last change replaced
}

// blockChange says which blocks an update replaced. It is zero if the source is
// the same as before.
type blockChange struct {
	first          int       // index of the first replaced block
	old, new       int       // how many were replaced, and by how many
	before         blockSize // extent of the blocks above
	oldMid, newMid blockSize // extent of the replaced blocks and of the new ones
}

// update makes src the source and reads the blocks that differ from the last
// one, or every block if all is set or the rules are others. read gets a block
// without its final line end and may keep parts of it. Many blocks are read on
// several goroutines at once.
func (c *blockCache[F]) update(rules dialect, src string, all bool, read func(block string) F) blockChange {
	all = all || rules != c.rules || len(c.sizes) == 0
	if !all && src == c.text {
		return blockChange{}
	}
	var (
		change    blockChange
		sizes     []blockSize
		oldText   = c.text
		unchanged int  // bytes at the end of both sources that are the same
		last      bool // the new blocks reach the end of the source
	)
	if !all {
		prefix := commonPrefix(oldText, src)
		for _, size := range c.sizes[:len(c.sizes)-1] {
			if change.before.bytes+size.bytes > prefix {
				break
			}
			change.before.add(size)
			change.first++
		}
		unchanged = commonSuffix(oldText[prefix:], src[prefix:])
	}
	kept := change.first          // the first old block that may be kept
	keptAt := change.before.bytes // where it starts
	for at := change.before.bytes; ; {
		var size blockSize
		size, last = nextBlock(rules, src[at:])
		sizes = append(sizes, size)
		change.newMid.add(size)
		at += size.bytes
		if last {
			change.oldMid = totalSize(c.sizes[change.first:])
			kept = len(c.sizes)
			break
		}
		if all || len(src)-at > unchanged {
			continue
		}
		// What follows is the end of the old source too. If a block started there,
		// the same blocks follow.
		same := len(oldText) - (len(src) - at)
		for kept < len(c.sizes)-1 && keptAt < same {
			keptAt += c.sizes[kept].bytes
			change.oldMid.add(c.sizes[kept])
			kept++
		}
		if keptAt == same {
			break
		}
	}
	change.old, change.new = kept-change.first, len(sizes)

	mid := src[change.before.bytes : change.before.bytes+change.newMid.bytes]
	if !all {
		mid = strings.Clone(mid) // or facts would keep a source per edit in memory
	}
	facts := readBlocks(mid, sizes, last, read)
	c.text, c.rules = src, rules
	if all {
		c.sizes, c.facts, c.cut = sizes, facts, c.facts
		return change
	}
	clear(c.cut)
	c.cut = append(c.cut[:0], c.facts[change.first:kept]...)
	c.sizes = slices.Replace(c.sizes, change.first, kept, sizes...)
	c.facts = slices.Replace(c.facts, change.first, kept, facts...)
	return change
}

// parallelBlocks is how many blocks are worth a goroutine: reading them takes
// about half a millisecond.
const parallelBlocks = 2048

// readBlocks reads the blocks of text, whose sizes are given. last says that the
// last one is that of the source, which has no line end.
func readBlocks[F any](text string, sizes []blockSize, last bool, read func(block string) F) []F {
	facts := make([]F, len(sizes))
	var wg sync.WaitGroup
	for start := 0; start < len(sizes); start += parallelBlocks {
		end := min(start+parallelBlocks, len(sizes))
		part, partSizes := text, sizes[start:end]
		readPart := func() {
			for i, size := range partSizes {
				block := part[:size.bytes]
				part = part[size.bytes:]
				if !last || start+i < len(sizes)-1 {
					block = block[:len(block)-1]
				}
				facts[start+i] = read(block)
			}
		}
		if end == len(sizes) {
			readPart()
			break
		}
		wg.Go(readPart)
		text = text[totalSize(partSizes).bytes:]
	}
	wg.Wait()
	return facts
}

func totalSize(sizes []blockSize) (total blockSize) {
	for _, size := range sizes {
		total.add(size)
	}
	return total
}

// nextBlock returns the extent of the block that src starts with, and whether it
// is the last one. A block ends at a line end outside of comments that go on.
func nextBlock(rules dialect, src string) (size blockSize, last bool) {
	s := newCodeScanner(rules)
	var end int // of the line
	for start := 0; ; start = end + 1 {
		start += s.skipComment(src[start:])
		end = strings.IndexByte(src[start:], '\n')
		if last = end < 0; last {
			end = len(src)
		} else {
			end += start
		}
		if line := src[start:end]; s.block != blockNone || s.continued || s.mayJoin(line) {
			for i, r := range line {
				s.step(r, byteAfter(src, start+i))
			}
		}
		if last || s.block == blockNone && !s.continued {
			break
		}
		s.step('\n', 0)
	}
	if !last {
		end++
	}
	block := src[:end]
	size = blockSize{bytes: end, runes: utf8.RuneCountInString(block), lines: strings.Count(block, "\n")}
	if last {
		size.lines++
	}
	return size, last
}

// compareChunk is how much of two strings is compared at once.
const compareChunk = 1024

// commonPrefix returns how many bytes a and b start with in common.
func commonPrefix(a, b string) int {
	n, limit := 0, min(len(a), len(b))
	for n+compareChunk <= limit && a[n:n+compareChunk] == b[n:n+compareChunk] {
		n += compareChunk
	}
	for n < limit && a[n] == b[n] {
		n++
	}
	return n
}

// commonSuffix returns how many bytes a and b end with in common.
func commonSuffix(a, b string) int {
	n, limit := 0, min(len(a), len(b))
	for n+compareChunk <= limit && a[len(a)-n-compareChunk:len(a)-n] == b[len(b)-n-compareChunk:len(b)-n] {
		n += compareChunk
	}
	for n < limit && a[len(a)-1-n] == b[len(b)-1-n] {
		n++
	}
	return n
}
