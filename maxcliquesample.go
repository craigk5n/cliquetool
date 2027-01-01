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

const stepsPerTimeCheck = 1024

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
	matrix *bitMatrix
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
	allowedFrom []int
	step        int
	random      uint64
	// How many nodes have been looked at, as a measure of time.
	work int64
}

func newWalk(matrix *bitMatrix, seed uint64) *walk {
	size := len(matrix.parts)
	w := &walk{
		matrix:         matrix,
		clique:         newChoices(size),
		addable:        newChoices(size),
		swappable:      newChoices(size),
		missing:        make([]int32, size),
		missingMembers: make([]int32, size),
		allowedFrom:    make([]int, size),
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
	for i, word := range w.matrix.row(node) {
		for unlinked := ^word; unlinked != 0; unlinked &= unlinked - 1 {
			other := i*64 + bits.TrailingZeros64(unlinked)
			if other == node || other >= len(w.missing) {
				continue
			}
			w.work++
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
	}
	w.work += int64(w.matrix.words)
}

func (w *walk) remove(node int) {
	w.clique.remove(node)
	w.addable.insert(node)
	for i, word := range w.matrix.row(node) {
		for unlinked := ^word; unlinked != 0; unlinked &= unlinked - 1 {
			other := i*64 + bits.TrailingZeros64(unlinked)
			if other == node || other >= len(w.missing) {
				continue
			}
			w.work++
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
	}
	w.work += int64(w.matrix.words)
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
		w.allowedFrom[other] = w.step + minTabuSteps + extra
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
	w.add(w.randomBelow(len(w.matrix.parts)))
}

// The parts for the nodes in the clique.
func (w *walk) parts() []int {
	parts := make([]int, len(w.clique.items))
	for i, node := range w.clique.items {
		parts[i] = w.matrix.parts[node]
	}
	return parts
}

// Look for a large clique until maxWork nodes have been looked at, or one of
// enough nodes is found.  A different seed, which must not be 0, gives a
// different search.  Returns the parts for its nodes.
func sampleCliques(matrix *bitMatrix, seed uint64, maxWork int64, enough int, limit *deadline) []int {
	best := []int{}
	if len(matrix.parts) == 0 {
		return best
	}
	w := newWalk(matrix, seed)
	for w.work < maxWork && len(best) < enough {
		w.restart()
		largest := 0
		for idle := 0; idle < maxIdleSteps && w.work < maxWork; idle++ {
			if len(w.clique.items) > largest {
				largest = len(w.clique.items)
				idle = 0
				if largest > len(best) {
					best = w.parts()
					if largest >= enough {
						break
					}
				}
			}
			w.change()
			if w.step%stepsPerTimeCheck == 0 && limit.hasPassed() {
				return best
			}
		}
	}
	return best
}
