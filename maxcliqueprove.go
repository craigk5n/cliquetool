package main

// Finding the largest clique in part of a graph, by ruling out everything else.
//
// This tries every way to grow a clique, except those that cannot beat the
// largest found.  To tell, it splits the nodes that could be added into classes
// in which no two are linked.  A clique has at most one from each, so it cannot
// grow by more than the number of classes.
//
// It is based on "An exact bit-parallel algorithm for the maximum clique
// problem" by San Segundo and others (2011), and "Infra-chromatic bound for
// exact maximum clique search" by San Segundo, Nikolaev and Batsyn (2015).

import "math/bits"

// How many words of bits to look at between each time.  This takes about a
// millisecond.
const workPerStopCheck = 1 << 20

// candidate is a node to add, and the most nodes that could be added from that
// one and those before it.
type candidate struct {
	node int32
	most int32
}

// proofLevel has the nodes that could be added to the clique at one point in the
// search.
type proofLevel struct {
	candidates []uint64
	// Those that must be tried, last first.  The rest need not be.
	toTry []candidate
}

// prover has space for the search, which can be used again.
type prover struct {
	matrix *bitMatrix
	// The clique being grown.
	clique []int32
	levels []proofLevel
	// Classes of nodes in which no two are linked, one after another.
	classes []uint64
	// For each class, whether it can no longer change, as it has been used in a
	// proof.
	used       []bool
	unassigned []uint64
	available  []uint64
	// How many words have been looked at since the last check of whether to stop.
	work       int
	shouldStop func() bool
}

func (p *prover) class(i int) []uint64 {
	return p.classes[i*p.matrix.words : (i+1)*p.matrix.words]
}

const several = -2

// The number that is in both sets, -1 if there are none, or several.
func onlyCommon(a []uint64, b []uint64) int {
	found := -1
	b = b[:len(a)]
	for i, word := range a {
		both := word & b[i]
		if both == 0 {
			continue
		}
		if both&(both-1) != 0 || found >= 0 {
			return several
		}
		found = i*64 + bits.TrailingZeros64(both)
	}
	return found
}

// Is anything in both a and b, and is anything in all three?
func findSharing(a []uint64, b []uint64, c []uint64) (bool, bool) {
	var any uint64
	b = b[:len(a)]
	c = c[:len(a)]
	for i, word := range a {
		both := word & b[i]
		any |= both
		if both&c[i] != 0 {
			return true, true
		}
	}
	return any != 0, false
}

// Try to show that a node can be included without needing another class.
func (p *prover) absorb(node int) bool {
	row := p.matrix.row(node)
	proofA, proofB := -1, -1
	for class := range p.used {
		if p.used[class] {
			continue
		}
		p.work += p.matrix.words
		other := onlyCommon(p.class(class), row)
		if other == several {
			continue
		}
		if other < 0 {
			setBit(p.class(class), node)
			return true
		}
		// The only thing in the way is the other node, so try to move it.
		otherRow := p.matrix.row(other)
		for target := range p.used {
			if target == class || p.used[target] {
				continue
			}
			p.work += p.matrix.words
			two, three := findSharing(p.class(target), otherRow, row)
			if !two {
				clearBit(p.class(class), other)
				setBit(p.class(class), node)
				setBit(p.class(target), other)
				return true
			}
			if !three && proofA < 0 {
				// A clique with both nodes has none from the target, so at most
				// two of these three.
				proofA, proofB = class, target
			}
		}
	}
	if proofA < 0 {
		return false
	}
	p.used[proofA] = true
	p.used[proofB] = true
	return true
}

// Remove every class, and make room for this many.
func (p *prover) clearClasses(count int) {
	p.classes = zeroedWords(p.classes, count*p.matrix.words)
	if cap(p.used) < count {
		p.used = make([]bool, count)
	}
	p.used = p.used[:count]
	for i := range p.used {
		p.used[i] = false
	}
}

// Choose which candidates to try adding to the clique, to get one of more than
// largest nodes.  Returns false if it stopped early.
func (p *prover) chooseWhatToTry(largest int) bool {
	level := &p.levels[len(p.clique)]
	level.toTry = level.toTry[:0]
	// Without anything that needs more classes than this, it is no larger.
	spare := largest - len(p.clique)
	p.clearClasses(spare)
	p.unassigned = append(p.unassigned[:0], level.candidates...)
	extra := 0
	for class := 0; firstBit(p.unassigned) >= 0; class++ {
		p.available = append(p.available[:0], p.unassigned...)
		before := len(level.toTry)
		for node := firstBit(p.available); node >= 0; node = firstBit(p.available) {
			clearBit(p.available, node)
			clearBit(p.unassigned, node)
			p.work += p.matrix.words
			if p.work >= workPerStopCheck {
				p.work = 0
				if p.shouldStop() {
					return false
				}
			}
			if class < spare {
				setBit(p.class(class), node)
			} else if p.absorb(node) {
				continue
			} else {
				level.toTry = append(level.toTry, candidate{int32(node), int32(spare + extra + 1)})
			}
			row := p.matrix.row(node)
			for i := range p.available {
				p.available[i] &^= row[i]
			}
		}
		if len(level.toTry) > before {
			extra++
		}
	}
	return true
}

// Add a node to the clique, and open a level for what can be added next.
func (p *prover) grow(node int) {
	depth := len(p.clique)
	p.clique = append(p.clique, int32(node))
	if len(p.levels) == depth+1 {
		p.levels = append(p.levels, proofLevel{})
	}
	old := p.levels[depth].candidates
	clearBit(old, node)
	next := append(p.levels[depth+1].candidates[:0], old...)
	for i, linked := range p.matrix.row(node) {
		next[i] &= linked
	}
	p.levels[depth+1].candidates = next
}

// Find the largest clique of more than smallest nodes, and return the parts for
// them, or nil if there is none.  If shouldStop returns true, this returns the largest so
// far instead.
func (p *prover) findLarger(matrix *bitMatrix, smallest int, shouldStop func() bool) []int {
	var best []int
	largest := smallest
	p.matrix = matrix
	p.shouldStop = shouldStop
	p.clique = p.clique[:0]
	if len(p.levels) == 0 {
		p.levels = append(p.levels, proofLevel{})
	}
	p.levels[0].candidates = matrix.all()
	for goOn := p.chooseWhatToTry(largest); goOn; {
		depth := len(p.clique)
		level := &p.levels[depth]
		last := len(level.toTry) - 1
		if last < 0 || depth+int(level.toTry[last].most) <= largest {
			if depth == 0 {
				return best
			}
			p.clique = p.clique[:depth-1]
			continue
		}
		node := int(level.toTry[last].node)
		level.toTry = level.toTry[:last]
		p.grow(node)
		if len(p.clique) > largest {
			largest = len(p.clique)
			best = make([]int, largest)
			for i, member := range p.clique {
				best[i] = matrix.parts[member]
			}
		}
		goOn = p.chooseWhatToTry(largest)
	}
	return best
}
