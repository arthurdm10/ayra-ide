package toolchain

import "context"

// layoutCFG places g's blocks and edges in character cells, so that it runs once,
// off the UI thread, whatever the font and scale. It only sets X, Y, W, H, Points
// and Back, and returns only ctx's error.
//
// So far it only marks Back, with a depth-first search from the entry and then
// from each block still unvisited, so that the edges without Back never form a
// cycle. X, Y, W, H and Points stay zero; layering, ordering and edge routing
// continue from here.
func layoutCFG(ctx context.Context, g *CFG) error {
	out := make([][]int, len(g.Blocks)) // edge indexes by source block
	for i, e := range g.Edges {
		out[e.From] = append(out[e.From], i)
	}
	const unvisited, onPath, done = 0, 1, 2
	state := make([]uint8, len(g.Blocks))
	type frame struct{ block, next int }
	for root := range g.Blocks {
		if err := ctx.Err(); err != nil {
			return err
		}
		if state[root] != unvisited {
			continue
		}
		state[root] = onPath
		for stack := []frame{{block: root}}; len(stack) > 0; {
			f := &stack[len(stack)-1]
			if f.next == len(out[f.block]) {
				state[f.block] = done
				stack = stack[:len(stack)-1]
				continue
			}
			e := &g.Edges[out[f.block][f.next]]
			f.next++
			switch state[e.To] {
			case onPath:
				e.Back = true
			case unvisited:
				state[e.To] = onPath
				stack = append(stack, frame{block: e.To})
			}
		}
	}
	return nil
}
