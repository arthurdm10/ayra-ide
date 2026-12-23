package toolchain

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"
)

// All sizes are in character cells.
const (
	// cfgPadCols is the room left of and right of a block's lines, for its
	// border and the selection marker.
	cfgPadCols = 2
	// cfgSpaceCols separates the blocks of a layer.
	cfgSpaceCols = 3
	// cfgLaneCols separates the lanes right of the blocks.
	cfgLaneCols = 2
	// cfgMaxSpan is the most layers a forward edge crosses with dummy nodes;
	// longer ones run in a lane, so that a shared exit stays cheap.
	cfgMaxSpan = 8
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

// size sets every block's W and H from the lines CFGBlock documents.
func (l *cfgLayout) size() error {
	for i := range l.g.Blocks {
		if err := l.ctx.Err(); err != nil {
			return err
		}
		b := &l.g.Blocks[i]
		b.H = 1 + b.Last - b.First + 1
		cols := utf8.RuneCountInString(b.Exit)
		if b.Exit != "" {
			b.H++
		}
		// A graph made by hand may have no instructions to measure.
		if b.Last < len(l.g.insns) {
			label := l.g.insns[b.First].Label
			if label == "" {
				label = fmt.Sprintf("0x%x", l.g.insns[b.First].Addr)
			}
			cols = max(cols, utf8.RuneCountInString(label))
			for j := b.First; j <= b.Last && cols < maxCFGBlockCols; j++ {
				in := &l.g.insns[j]
				n := utf8.RuneCountInString(in.Text)
				if in.Symbol != "" && !strings.Contains(in.Text, in.Symbol+">") {
					n += utf8.RuneCountInString(in.Symbol) + len(" <>")
				}
				cols = max(cols, n)
			}
		}
		// Even, so that centered blocks share their middle column.
		b.W = (min(cols, maxCFGBlockCols)+1)&^1 + 2*cfgPadCols
	}
	return nil
}

// layer marks the back edges and puts each block on the layer after its furthest
// predecessor, ignoring them. A Detached block that nothing leads to counts, here
// only, as a successor of the indirect jump before it.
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
		if !b.Detached || entered[i] {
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
	const unvisited, onPath, done = 0, 1, 2
	state := make([]uint8, len(blocks))
	finished := make([]int, 0, len(blocks))
	forward := make([][]int, len(blocks)) // successors without the back edges
	type frame struct{ block, next int }
	for _, root := range roots {
		if err := l.ctx.Err(); err != nil {
			return err
		}
		if root >= len(blocks) || state[root] != unvisited {
			continue
		}
		state[root] = onPath
		for stack := []frame{{block: root}}; len(stack) > 0; {
			f := &stack[len(stack)-1]
			from := f.block
			if f.next == len(out[from]) {
				state[from] = done
				finished = append(finished, from)
				stack = stack[:len(stack)-1]
				continue
			}
			k := out[from][f.next]
			f.next++
			back := state[k.to] == onPath
			if k.edge >= 0 {
				l.g.Edges[k.edge].Back = back
			}
			if !back {
				forward[from] = append(forward[from], k.to)
			}
			if state[k.to] == unvisited {
				state[k.to] = onPath
				stack = append(stack, frame{block: k.to})
			}
		}
	}

	l.nodes = make([]cfgNode, len(blocks))
	// The reverse of the finishing order is topological.
	for _, from := range slices.Backward(finished) {
		for _, to := range forward[from] {
			l.nodes[to].layer = max(l.nodes[to].layer, l.nodes[from].layer+1)
		}
	}
	for from := range out {
		for _, k := range out[from] {
			if k.edge < 0 && slices.Contains(forward[from], k.to) {
				l.link(from, k.to)
			}
		}
	}
	return nil
}

func (l *cfgLayout) link(up, down int) {
	l.nodes[up].down = append(l.nodes[up].down, down)
	l.nodes[down].up = append(l.nodes[down].up, up)
}

// order adds the dummy nodes and sorts each layer by the average position of
// each node's neighbors, sweeping down and up twice.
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
	for sweep := range 4 {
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
	}
	return nil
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
