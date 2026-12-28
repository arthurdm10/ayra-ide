package toolchain

import (
	"cmp"
	"context"
	"fmt"
	"math"
	"slices"
	"unicode/utf8"
)

// All sizes are in character cells.
const (
	// CFGPadCols is the room left of and right of a block's lines, for its
	// border and the selection marker. It is exported so that whatever draws a
	// block starts its lines where the layout measured them.
	CFGPadCols = 2
	// cfgSpaceCols separates the blocks of a layer.
	cfgSpaceCols = 3
	// cfgLaneCols separates the lanes right of the blocks.
	cfgLaneCols = 2
	// cfgMaxSpan is the most layers a forward edge crosses with dummy nodes;
	// longer ones run in a lane, so that a shared exit stays cheap.
	cfgMaxSpan = 8
	// cfgSweeps is how often the layers are sorted. On real functions, eight
	// sweeps leave few more crossings than fifty.
	cfgSweeps = 8
)

// layoutCFG places g's blocks and edges in character cells, so that it runs once,
// off the UI thread, whatever the font and scale. It only sets X, Y, W, H, Points
// and Back (CFG.W and CFG.H included), and returns only ctx's error. Points are
// grid positions: a block covers X to X+W and Y to Y+H, its edges leave from the
// bottom border and arrive at the top one.
func layoutCFG(ctx context.Context, g *CFG) error {
	l := &cfgLayout{ctx: ctx, g: g}
	for _, phase := range []func() error{l.size, l.layer, l.order, l.place, l.route} {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := phase(); err != nil {
			return err
		}
	}
	return nil
}

// cfgNode is a block, or a dummy holding a column free for an edge that crosses
// a layer.
type cfgNode struct {
	layer, x, w int
	up, down    []int // neighbors in the layers above and below
}

// cfgRoute is the way of one edge: vertical at xs[0] out of its block, then one
// horizontal step to xs[i+1] in gap gaps[i]. Steps with the same key in a gap
// end at the same place and may share a row. Gap n is above layer n.
type cfgRoute struct {
	xs, gaps, keys []int
}

type cfgLayout struct {
	ctx    context.Context
	g      *CFG
	nodes  []cfgNode // the blocks, in order, then the dummies
	layers [][]int   // node indexes from left to right
	chains [][]int   // nodes of each edge from From to To, nil for a lane edge
	width  int       // right border of the widest layer
}

// LineCount returns the number of lines of g.Blocks[block], which is its H.
func (g *CFG) LineCount(block int) int {
	b := &g.Blocks[block]
	n := 1 + b.Last - b.First + 1
	if b.Exit != "" {
		n++
	}
	return n
}

// Line returns line i, from 0 to LineCount(block)-1, of g.Blocks[block], cut at
// maxCFGBlockCols runes. insn is the index into Disassembly.Insns of an
// instruction line, and -1 for the label and exit lines. It builds that line
// only, so that drawing a long block costs what is visible of it. The layout
// sizes the blocks with it.
func (g *CFG) Line(block, i int) (text string, insn int) {
	b := &g.Blocks[block]
	insn = -1
	switch {
	case i > b.Last-b.First+1:
		text = b.Exit
	case i > 0:
		insn = b.First + i - 1
		// A graph made by hand may have no instructions to show.
		if insn < len(g.insns) {
			in := &g.insns[insn]
			text = in.Text
			if note := in.SymbolNote(); note != "" {
				text += " " + note
			}
		}
	case b.First < len(g.insns):
		text = g.insns[b.First].Label
		if text == "" {
			text = fmt.Sprintf("0x%x", g.insns[b.First].Addr)
		}
	}
	cols := 0
	for at := range text {
		if cols == maxCFGBlockCols {
			return text[:at], insn
		}
		cols++
	}
	return text, insn
}

// size sets every block's W and H from its lines.
func (l *cfgLayout) size() error {
	for i := range l.g.Blocks {
		b := &l.g.Blocks[i]
		b.H = l.g.LineCount(i)
		cols := 0
		for j := 0; j < b.H && cols < maxCFGBlockCols; j++ {
			if j%ctxCheckInsns == 0 {
				if err := l.ctx.Err(); err != nil {
					return err
				}
			}
			text, _ := l.g.Line(i, j)
			cols = max(cols, utf8.RuneCountInString(text))
		}
		// Even, so that centered blocks share their middle column.
		b.W = (cols+1)&^1 + 2*CFGPadCols
	}
	return nil
}

// layer marks the back edges and puts each block on the layer after its furthest
// predecessor, ignoring them. A Detached block also counts, here only, as a
// successor of the indirect jump before it, whatever else leads to it: it always
// lies below that jump.
func (l *cfgLayout) layer() error {
	blocks := l.g.Blocks
	type link struct{ to, edge int } // edge is -1 for the layering-only links
	out := make([][]link, len(blocks))
	entered := make([]bool, len(blocks))
	for i, e := range l.g.Edges {
		out[e.From] = append(out[e.From], link{e.To, i})
		entered[e.To] = true
	}
	var jumps []int // blocks ending in an indirect jump, by address
	for i, b := range blocks {
		if b.Exit == exitUnknown {
			jumps = append(jumps, i)
		}
	}
	byFirst := func(i, first int) int { return cmp.Compare(blocks[i].First, first) }
	slices.SortFunc(jumps, func(a, b int) int { return byFirst(a, blocks[b].First) })
	for i, b := range blocks {
		if !b.Detached {
			continue
		}
		if n, _ := slices.BinarySearchFunc(jumps, b.First, byFirst); n > 0 {
			out[jumps[n-1]] = append(out[jumps[n-1]], link{i, -1})
			entered[i] = true
		}
	}

	// The search starts at the entry, then where nothing leads, then at whatever
	// only a cycle leads to.
	roots := make([]int, 0, 2*len(blocks))
	roots = append(roots, 0)
	for i := range blocks {
		if !entered[i] {
			roots = append(roots, i)
		}
	}
	for i := range blocks {
		roots = append(roots, i)
	}
	forward := make([][]int, len(blocks)) // successors without the back edges
	waiting := make([]int, len(blocks))   // how many of those lead to each block
	keep := func(from, to int) {
		forward[from] = append(forward[from], to)
		waiting[to]++
	}
	// The layering-only links are kept first: they all go to higher addresses, so
	// they form no cycle, and the edge that would close one through them is the
	// loop's.
	for from := range out {
		for _, k := range out[from] {
			if k.edge < 0 {
				keep(from, k.to)
			}
		}
	}
	// The depth-first search orders the edges; one is back when its target
	// already leads to its source.
	visited := make([]bool, len(blocks))
	type frame struct{ block, next int }
	for _, root := range roots {
		if root >= len(blocks) || visited[root] {
			continue
		}
		visited[root] = true
		for stack := []frame{{block: root}}; len(stack) > 0; {
			if err := l.ctx.Err(); err != nil {
				return err
			}
			f := &stack[len(stack)-1]
			from := f.block
			if f.next == len(out[from]) {
				stack = stack[:len(stack)-1]
				continue
			}
			k := out[from][f.next]
			f.next++
			if k.edge >= 0 {
				back := leads(forward, k.to, from)
				l.g.Edges[k.edge].Back = back
				if !back {
					keep(from, k.to)
				}
			}
			if !visited[k.to] {
				visited[k.to] = true
				stack = append(stack, frame{block: k.to})
			}
		}
	}

	l.nodes = make([]cfgNode, len(blocks))
	var ready []int // blocks whose predecessors all have their layer
	for i := range blocks {
		if waiting[i] == 0 {
			ready = append(ready, i)
		}
	}
	for i := 0; i < len(ready); i++ {
		from := ready[i]
		for _, to := range forward[from] {
			l.nodes[to].layer = max(l.nodes[to].layer, l.nodes[from].layer+1)
			if waiting[to]--; waiting[to] == 0 {
				ready = append(ready, to)
			}
		}
	}
	for from := range out {
		for _, k := range out[from] {
			if k.edge < 0 && l.nodes[k.to].layer == l.nodes[from].layer+1 {
				l.link(from, k.to)
			}
		}
	}
	return nil
}

// leads reports a path from block from to block to, or that they are the same.
func leads(next [][]int, from, to int) bool {
	seen := make([]bool, len(next))
	seen[from] = true
	for queue := []int{from}; len(queue) > 0; queue = queue[1:] {
		if queue[0] == to {
			return true
		}
		for _, n := range next[queue[0]] {
			if !seen[n] {
				seen[n] = true
				queue = append(queue, n)
			}
		}
	}
	return false
}

func (l *cfgLayout) link(up, down int) {
	l.nodes[up].down = append(l.nodes[up].down, down)
	l.nodes[down].up = append(l.nodes[down].up, up)
}

// order adds the dummy nodes and sorts each layer by the average position of
// each node's neighbors, sweeping down and up in turn. A sweep can make things
// worse, so the order with the fewest crossings is kept.
func (l *cfgLayout) order() error {
	l.chains = make([][]int, len(l.g.Edges))
	for i, e := range l.g.Edges {
		span := l.nodes[e.To].layer - l.nodes[e.From].layer
		if e.Back || span > cfgMaxSpan {
			continue
		}
		chain := []int{e.From}
		for n := 1; n < span; n++ {
			l.nodes = append(l.nodes, cfgNode{layer: l.nodes[e.From].layer + n, w: 1})
			chain = append(chain, len(l.nodes)-1)
		}
		l.chains[i] = append(chain, e.To)
		for j := 1; j < len(l.chains[i]); j++ {
			l.link(l.chains[i][j-1], l.chains[i][j])
		}
	}

	pos := make([]int, len(l.nodes))
	for i, n := range l.nodes {
		for len(l.layers) <= n.layer {
			l.layers = append(l.layers, nil)
		}
		pos[i] = len(l.layers[n.layer])
		l.layers[n.layer] = append(l.layers[n.layer], i)
	}
	mean := make([]float64, len(l.nodes))
	var best [][]int
	fewest := math.MaxInt
	for sweep := 0; sweep < cfgSweeps && fewest > 0; sweep++ {
		down := sweep%2 == 0
		for i := range l.layers {
			if err := l.ctx.Err(); err != nil {
				return err
			}
			layer := l.layers[i]
			if !down {
				layer = l.layers[len(l.layers)-1-i]
			}
			for _, v := range layer {
				near := l.nodes[v].up
				if !down {
					near = l.nodes[v].down
				}
				sum := 0
				for _, u := range near {
					sum += pos[u]
				}
				mean[v] = float64(pos[v])
				if len(near) > 0 {
					mean[v] = float64(sum) / float64(len(near))
				}
			}
			slices.SortStableFunc(layer, func(a, b int) int { return cmp.Compare(mean[a], mean[b]) })
			for p, v := range layer {
				pos[v] = p
			}
		}
		if n := l.crossings(pos); n < fewest {
			fewest, best = n, make([][]int, len(l.layers))
			for i, layer := range l.layers {
				best[i] = slices.Clone(layer)
			}
		}
	}
	l.layers = best
	return nil
}

// crossings counts the pairs of links between neighboring layers that cross, with
// each node at its position in its layer.
func (l *cfgLayout) crossings(pos []int) int {
	n := 0
	var ends []int // where the links from the nodes so far end, sorted
	for _, layer := range l.layers {
		ends = ends[:0]
		for _, v := range layer {
			for _, to := range l.nodes[v].down {
				after, _ := slices.BinarySearch(ends, pos[to]+1)
				n += len(ends) - after
			}
			for _, to := range l.nodes[v].down {
				at, _ := slices.BinarySearch(ends, pos[to])
				ends = slices.Insert(ends, at, pos[to])
			}
		}
	}
	return n
}

// place sets every node's column, with the layers centered on each other.
func (l *cfgLayout) place() error {
	for i, b := range l.g.Blocks {
		l.nodes[i].w = b.W
	}
	widths := make([]int, len(l.layers))
	for i, layer := range l.layers {
		for _, v := range layer {
			l.nodes[v].x = widths[i]
			widths[i] += l.nodes[v].w + cfgSpaceCols
		}
		widths[i] -= cfgSpaceCols
		l.width = max(l.width, widths[i])
	}
	l.width = (l.width + 1) &^ 1
	for i, layer := range l.layers {
		for _, v := range layer {
			l.nodes[v].x += (l.width - widths[i]) / 2
		}
	}
	for i := range l.g.Blocks {
		l.g.Blocks[i].X = l.nodes[i].x
	}
	return nil
}

// cfgSpan is a stretch of a row or of a lane, taken by everything with its key.
type cfgSpan struct{ key, lo, hi int }

// packSpans gives each span the first track where it touches no other, and
// returns the track of each key and the number of tracks. It merges spans with
// the same key.
func packSpans(spans []cfgSpan) (map[int]int, int) {
	slices.SortFunc(spans, func(a, b cfgSpan) int { return cmp.Compare(a.key, b.key) })
	merged := spans[:0]
	for _, s := range spans {
		if n := len(merged); n > 0 && merged[n-1].key == s.key {
			merged[n-1].lo, merged[n-1].hi = min(merged[n-1].lo, s.lo), max(merged[n-1].hi, s.hi)
			continue
		}
		merged = append(merged, s)
	}
	slices.SortStableFunc(merged, func(a, b cfgSpan) int { return cmp.Compare(a.lo, b.lo) })
	track := make(map[int]int, len(merged))
	var ends []int
	for _, s := range merged {
		t := slices.IndexFunc(ends, func(end int) bool { return end < s.lo })
		if t < 0 {
			t, ends = len(ends), append(ends, 0)
		}
		ends[t], track[s.key] = s.hi, t
	}
	return track, len(ends)
}

// route gives lane edges their lane, each horizontal step its row and each layer
// its height, then writes the edges' points and the graph's size.
func (l *cfgLayout) route() error {
	edges, blocks := l.g.Edges, l.g.Blocks

	// Edges to one block share its lane.
	var spans []cfgSpan
	for i, e := range edges {
		if l.chains[i] != nil {
			continue
		}
		from, to := l.nodes[e.From].layer+1, l.nodes[e.To].layer
		spans = append(spans, cfgSpan{e.To, min(from, to), max(from, to)})
	}
	lane, lanes := packSpans(spans)
	l.g.W = l.width
	if lanes > 0 {
		l.g.W = l.width + 1 + cfgLaneCols*(lanes-1) + 1
	}

	routes := make([]cfgRoute, len(edges))
	out := make([][]int, len(blocks))
	for i, e := range edges {
		r, to := &routes[i], &l.nodes[e.To]
		r.xs = []int{0} // the port, set below
		if chain := l.chains[i]; chain != nil {
			for j, v := range chain[1:] {
				x := l.nodes[v].x
				if v == e.To {
					x += to.w / 2
				}
				r.xs, r.keys = append(r.xs, x), append(r.keys, v)
				r.gaps = append(r.gaps, l.nodes[e.From].layer+j+1)
			}
		} else {
			r.xs = append(r.xs, l.width+1+cfgLaneCols*lane[e.To], to.x+to.w/2)
			r.gaps = []int{l.nodes[e.From].layer + 1, to.layer}
			r.keys = []int{len(l.nodes) + e.To, e.To}
		}
		out[e.From] = append(out[e.From], i)
	}
	// Each edge leaves its block through its own port, in the order of where it
	// goes, so that fewer of them cross.
	for from, list := range out {
		slices.SortStableFunc(list, func(a, b int) int { return cmp.Compare(routes[a].xs[1], routes[b].xs[1]) })
		for k, i := range list {
			routes[i].xs[0] = blocks[from].X + blocks[from].W*(k+1)/(len(list)+1)
		}
	}

	steps := make([][]cfgSpan, len(l.layers)+1) // by gap
	for _, r := range routes {
		for i, gap := range r.gaps {
			if a, b := r.xs[i], r.xs[i+1]; a != b {
				steps[gap] = append(steps[gap], cfgSpan{r.keys[i], min(a, b), max(a, b)})
			}
		}
	}
	rows := make([]map[int]int, len(steps))
	tops := make([]int, len(steps)) // first row of each gap
	y := 0
	for gap := range steps {
		if err := l.ctx.Err(); err != nil {
			return err
		}
		var n int
		rows[gap], n = packSpans(steps[gap])
		tops[gap] = y
		if gap == len(l.layers) {
			if n > 0 {
				y += n + 1
			}
			break
		}
		// A row below the blocks above, one for each track, at least two in all.
		y += max(n, 1) + 1
		height := 0
		for _, v := range l.layers[gap] {
			if v < len(blocks) {
				blocks[v].Y = y
				height = max(height, blocks[v].H)
			}
		}
		y += height
	}
	l.g.H = y

	for i := range edges {
		e, r := &edges[i], &routes[i]
		from, to := &blocks[e.From], &blocks[e.To]
		points := []CFGPoint{{r.xs[0], from.Y + from.H}}
		for j, gap := range r.gaps {
			if r.xs[j] != r.xs[j+1] {
				row := tops[gap] + 1 + rows[gap][r.keys[j]]
				points = append(points, CFGPoint{r.xs[j], row}, CFGPoint{r.xs[j+1], row})
			}
		}
		points = append(points, CFGPoint{r.xs[len(r.xs)-1], to.Y})
		e.Points = points
	}
	return nil
}
