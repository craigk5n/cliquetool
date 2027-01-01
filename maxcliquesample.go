package main

// Quickly finding a clique that is likely to be one of the largest.
//
// This is a tabu search: it changes one clique over and over, adding a node if
// it can, or else swapping one for another.  Nodes that were just removed cannot
// come back for a while, so that it does not go around in circles.  It cannot
// tell if there is anything larger than what it finds.
//
// It follows "Multi-neighborhood tabu search for the maximum weight clique
// problem" by Wu, Hao and Glover (2012).

import "math/bits"

// Start again from another node after this many steps with no improvement.
const maxIdleSteps = 10000

// How many steps a removed node must stay out for, at least.
const minTabuSteps = 7

const stepsPerCheck = 1024

// Listing the nodes that each is not linked to is faster for dense graphs, but
// needs more memory.  At this limit, it could be 64 MB.
const maxListed = 4096

// unlinkedNodes has the nodes that each node is not linked to.  Samples can share
// this.
type unlinkedNodes struct {
	matrix *bitMatrix
	// Those for each node, in order.  This is nil if there are too many nodes.
	lists [][]int32
}

func newUnlinkedNodes(matrix *bitMatrix, maxListed int) *unlinkedNodes {
	u := &unlinkedNodes{matrix: matrix}
	if size := len(matrix.parts); size <= maxListed {
		lists := make([][]int32, size)
		for node := range lists {
			lists[node] = u.of(node, nil)
		}
		u.lists = lists
	}
	return u
}

// The nodes that one is not linked to, in order.  This may use space, which can
// be nil, to store them.
func (u *unlinkedNodes) of(node int, space []int32) []int32 {
	if u.lists != nil {
		return u.lists[node]
	}
	unlinked := space[:0]
	for i, word := range u.matrix.row(node) {
		for left := ^word; left != 0; left &= left - 1 {
			other := i*64 + bits.TrailingZeros64(left)
			if other != node && other < len(u.matrix.parts) {
				unlinked = append(unlinked, int32(other))
			}
		}
	}
	return unlinked
}

// choices is a set that can quickly add, remove, and choose at random.
type choices struct {
	items []int32
	// Where each number is in items, if it is.
	positions []int32
}

func newChoices(size int) choices {
	return choices{items: make([]int32, 0, size), positions: make([]int32, size)}
}

func (c *choices) insert(item int) {
	c.positions[item] = int32(len(c.items))
	c.items = append(c.items, int32(item))
}

func (c *choices) remove(item int) {
	position := c.positions[item]
	last := len(c.items) - 1
	moved := c.items[last]
	c.items[position] = moved
	c.positions[moved] = position
	c.items = c.items[:last]
}

// walk is a clique being changed, and how every other node relates to it.
type walk struct {
	unlinked *unlinkedNodes
	// Used to list unlinked nodes.
	space  []int32
	clique choices
	// Nodes that link to all of the clique.
	addable choices
	// Nodes that link to all of the clique but one.
	swappable choices
	// How many members of the clique each node does not link to.
	missing []int32
	// Those members combined with exclusive or.  If there is one, this is it.
	missingMembers []int32
	// The step at which each node can be added again.
	allowedFrom []int64
	// A long hunt takes more steps than 32 bits can count.
	step   int64
	random uint64
	// How many nodes have been looked at, as a measure of time.
	work int64
}

func newWalk(unlinked *unlinkedNodes, seed uint64) *walk {
	size := len(unlinked.matrix.parts)
	w := &walk{
		unlinked:       unlinked,
		space:          make([]int32, 0, size),
		clique:         newChoices(size),
		addable:        newChoices(size),
		swappable:      newChoices(size),
		missing:        make([]int32, size),
		missingMembers: make([]int32, size),
		allowedFrom:    make([]int64, size),
		random:         seed,
	}
	for i := 0; i < size; i++ {
		w.addable.insert(i)
	}
	return w
}

// A number below limit, which must be below 2^32.  These are the same each time
// (xorshift64*).
func (w *walk) randomBelow(limit int) int {
	w.random ^= w.random >> 12
	w.random ^= w.random << 25
	w.random ^= w.random >> 27
	high := w.random * 0x2545f4914f6cdd1d >> 32
	return int(high * uint64(limit) >> 32)
}

func (w *walk) add(node int) {
	w.addable.remove(node)
	w.clique.insert(node)
	unlinked := w.unlinked.of(node, w.space)
	for _, id := range unlinked {
		other := int(id)
		w.missing[other]++
		w.missingMembers[other] ^= int32(node)
		switch w.missing[other] {
		case 1:
			w.addable.remove(other)
			w.swappable.insert(other)
		case 2:
			w.swappable.remove(other)
		}
	}
	w.work += int64(len(unlinked) + w.unlinked.matrix.words)
}

func (w *walk) remove(node int) {
	w.clique.remove(node)
	w.addable.insert(node)
	unlinked := w.unlinked.of(node, w.space)
	for _, id := range unlinked {
		other := int(id)
		w.missing[other]--
		w.missingMembers[other] ^= int32(node)
		switch w.missing[other] {
		case 0:
			w.swappable.remove(other)
			w.addable.insert(other)
		case 1:
			w.swappable.insert(other)
		}
	}
	w.work += int64(len(unlinked) + w.unlinked.matrix.words)
}

// Choose one that is allowed now, starting the search from a random place.
// Returns -1 if there are none.
func (w *walk) choose(from *choices) int {
	count := len(from.items)
	if count == 0 {
		return -1
	}
	start := w.randomBelow(count)
	for i := 0; i < count; i++ {
		position := start + i
		if position >= count {
			position -= count
		}
		node := int(from.items[position])
		if w.allowedFrom[node] <= w.step {
			return node
		}
	}
	return -1
}

// Add, swap or remove a node.
func (w *walk) change() {
	w.step++
	if node := w.choose(&w.addable); node >= 0 {
		w.add(node)
	} else if node := w.choose(&w.swappable); node >= 0 {
		other := int(w.missingMembers[node])
		extra := w.randomBelow(len(w.swappable.items))
		w.allowedFrom[other] = w.step + minTabuSteps + int64(extra)
		w.remove(other)
		w.add(node)
	} else if len(w.clique.items) > 0 {
		node := int(w.clique.items[w.randomBelow(len(w.clique.items))])
		w.allowedFrom[node] = w.step + minTabuSteps
		w.remove(node)
	}
}

func (w *walk) restart() {
	for len(w.clique.items) > 0 {
		w.remove(int(w.clique.items[len(w.clique.items)-1]))
	}
	w.add(w.randomBelow(len(w.missing)))
}

// The parts for the nodes in the clique.
func (w *walk) parts() []int {
	parts := make([]int, len(w.clique.items))
	for i, node := range w.clique.items {
		parts[i] = w.unlinked.matrix.parts[node]
	}
	return parts
}

// Look for a large clique until maxWork nodes have been looked at, one of enough
// nodes is found, or shouldStop returns true.  A different seed, which must not be
// 0, gives a different search.  Calls onLarger, unless it is nil, with each clique
// that is larger than any before it.  Returns the last.  These have the parts for
// the nodes.
func sampleCliques(unlinked *unlinkedNodes, seed uint64, maxWork int64, enough int, shouldStop func() bool, onLarger func([]int)) []int {
	best := []int{}
	if len(unlinked.matrix.parts) == 0 {
		return best
	}
	w := newWalk(unlinked, seed)
	for w.work < maxWork && len(best) < enough {
		w.restart()
		largest := 0
		for idle := 0; idle < maxIdleSteps && w.work < maxWork; idle++ {
			if len(w.clique.items) > largest {
				largest = len(w.clique.items)
				idle = 0
				if largest > len(best) {
					best = w.parts()
					if onLarger != nil {
						onLarger(best)
					}
					if largest >= enough {
						break
					}
				}
			}
			w.change()
			if w.step%stepsPerCheck == 0 && shouldStop() {
				return best
			}
		}
	}
	return best
}
