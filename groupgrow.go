package main

// Growing cliques from many starting points, using several threads.

import (
	"math/bits"
	"sort"
	"sync"
	"sync/atomic"
)

// How many items to give each thread at a time.  Threads do not see what the
// others find until all are done, so more would mean more repeated work.
const itemsPerThread = 4

// Limits the repeated work if there are far more threads than processors.
const maxBatchSize = 256

const noPosition = -1

// The most neighbors to store rows for, as they take memory in proportion to the
// square of this.  At this limit, they take 32 MB for each thread.
const maxStored = 16 * 1024

// knownGroups holds the groups found so far, and an index of which ones each
// node is in.  The index makes it quick to tell if a clique is part of one.
type knownGroups struct {
	groupDb *GroupDb
	// Positions in groupDb.groups for each node, in ascending order.
	groupsOf [][]int
}

func newKnownGroups(db *NodeDb, groupDb *GroupDb) *knownGroups {
	known := &knownGroups{groupDb: groupDb, groupsOf: make([][]int, len(db.nodes))}
	for i := range groupDb.groups {
		known.index(groupDb.groups[i].ids, i)
	}
	return known
}

func (known *knownGroups) index(ids []int, position int) {
	for _, id := range ids {
		known.groupsOf[id] = append(known.groupsOf[id], position)
	}
}

func (known *knownGroups) add(ids []int) {
	known.index(ids, len(known.groupDb.groups))
	known.groupDb.groups = append(known.groupDb.groups, Group{groupName: generateGroupName(), ids: ids})
}

// Are all of these nodes in a group at a position from start up to end?
func (known *knownGroups) covers(start int, end int, ids []int) bool {
	// Any such group is listed for every node, so use the shortest list.
	shortest := known.groupsOf[ids[0]]
	for _, id := range ids[1:] {
		if len(known.groupsOf[id]) < len(shortest) {
			shortest = known.groupsOf[id]
		}
	}
	for i := len(shortest) - 1; i >= 0 && shortest[i] >= start; i-- {
		if shortest[i] < end && containsAll(known.groupDb.groups[shortest[i]].ids, ids) {
			return true
		}
	}
	return false
}

// Does superset contain every id in subset?
func containsAll(superset []int, subset []int) bool {
	if len(superset) < len(subset) {
		return false
	}
	for _, id := range subset {
		if !isInArray(superset, id) {
			return false
		}
	}
	return true
}

// neighborhood holds the links between the neighbors of one node, stored as
// bits.  This makes it quick to grow cliques that include the node, as adding a
// node to a clique only removes candidates.  It can be moved from node to node,
// which saves allocating memory again.
type neighborhood struct {
	db *NodeDb
	// The node, or -1 at first.
	center int
	// Its neighbors.  A "position" is a place in this list.
	neighbors []int
	// The position of each node in the NodeDb, or noPosition.
	positions []int32
	// The number of words in a row.
	words int
	// The most neighbors to store rows for.
	maxStored int
	// A row of bits for each neighbor, for the neighbors it links to.  If there
	// are too many to store, this is space for one, filled in when needed.
	rows []uint64
	// The neighbors that link to every node in the current clique.
	candidates []uint64
}

func newNeighborhood(db *NodeDb) *neighborhood {
	n := &neighborhood{db: db, center: -1, maxStored: maxStored, positions: make([]int32, len(db.nodes))}
	for i := range n.positions {
		n.positions[i] = noPosition
	}
	return n
}

func (n *neighborhood) isStored() bool {
	return len(n.neighbors) <= n.maxStored
}

func (n *neighborhood) storedRow(position int) []uint64 {
	return n.rows[position*n.words : (position+1)*n.words]
}

// Set the bits for the neighbor at this position in a row of zeros.
func (n *neighborhood) fillRow(position int, row []uint64) {
	id := n.neighbors[position]
	for _, linked := range n.db.nodes[id].links {
		if other := n.positions[linked]; other != noPosition && linked != id {
			row[other/64] |= 1 << (uint(other) % 64)
		}
	}
}

// Count the candidates that the neighbor at this position links to.
func (n *neighborhood) countLinkedCandidates(position int) int {
	count := 0
	if n.isStored() {
		row := n.storedRow(position)
		for i, candidates := range n.candidates {
			count += bits.OnesCount64(row[i] & candidates)
		}
		return count
	}
	id := n.neighbors[position]
	for _, linked := range n.db.nodes[id].links {
		if other := n.positions[linked]; other != noPosition && linked != id {
			count += int(n.candidates[other/64] >> (uint(other) % 64) & 1)
		}
	}
	return count
}

// Return a slice of zeros, using the memory of an old one if it is big enough.
func zeroedWords(old []uint64, size int) []uint64 {
	if cap(old) < size {
		return make([]uint64, size)
	}
	words := old[:size]
	for i := range words {
		words[i] = 0
	}
	return words
}

func (n *neighborhood) moveTo(center int) {
	if n.center == center {
		return
	}
	for _, id := range n.neighbors {
		n.positions[id] = noPosition
	}
	n.center = center
	n.neighbors = n.neighbors[:0]
	for _, id := range n.db.nodes[center].links {
		// The input can link a node to itself, which means nothing here.
		if id != center {
			n.positions[id] = int32(len(n.neighbors))
			n.neighbors = append(n.neighbors, id)
		}
	}
	n.words = (len(n.neighbors) + 63) / 64
	if !n.isStored() {
		n.rows = zeroedWords(n.rows, n.words)
		return
	}
	n.rows = zeroedWords(n.rows, len(n.neighbors)*n.words)
	for i := range n.neighbors {
		n.fillRow(i, n.storedRow(i))
	}
}

// Start from a clique, which must not be empty.
func (n *neighborhood) start(clique []int) {
	n.moveTo(clique[0])
	n.candidates = zeroedWords(n.candidates, n.words)
	for i := range n.candidates {
		n.candidates[i] = ^uint64(0)
	}
	// There are no bits for positions after the last.
	if extra := uint(n.words*64 - len(n.neighbors)); extra > 0 {
		n.candidates[n.words-1] >>= extra
	}
	for _, id := range clique[1:] {
		n.requireLink(int(n.positions[id]))
	}
}

// Rule out candidates that do not link to the neighbor at this position.
func (n *neighborhood) requireLink(position int) {
	var row []uint64
	if n.isStored() {
		row = n.storedRow(position)
	} else {
		n.rows = zeroedWords(n.rows, n.words)
		n.fillRow(position, n.rows)
		row = n.rows
	}
	for i, linked := range row {
		n.candidates[i] &= linked
	}
}

// The positions of the candidates, in order.
func (n *neighborhood) candidatePositions() []int {
	positions := []int{}
	for i, word := range n.candidates {
		for ; word != 0; word &= word - 1 {
			positions = append(positions, i*64+bits.TrailingZeros64(word))
		}
	}
	return positions
}

// The nodes that link to all of the current clique.  Those with the fewest
// links overall are first.
func (n *neighborhood) candidateIds() []int {
	ids := n.candidatePositions()
	for i, position := range ids {
		ids[i] = n.neighbors[position]
	}
	sort.SliceStable(ids, func(i, j int) bool {
		return len(n.db.nodes[ids[i]].links) < len(n.db.nodes[ids[j]].links)
	})
	return ids
}

// The position of the candidate that links to the most others.  Of those tied,
// the one with the fewest links overall, then the first.  Returns noPosition if
// there are none.
func (n *neighborhood) bestPosition() int {
	best, most, fewest := noPosition, 0, 0
	for i, word := range n.candidates {
		for ; word != 0; word &= word - 1 {
			position := i*64 + bits.TrailingZeros64(word)
			links := n.countLinkedCandidates(position)
			if best != noPosition && links < most {
				continue
			}
			overall := len(n.db.nodes[n.neighbors[position]].links)
			if best == noPosition || links > most || overall < fewest {
				best, most, fewest = position, links, overall
			}
		}
	}
	return best
}

// Add the best candidate to the current clique, if there is one.  Returns the
// clique and whether it grew.
func (n *neighborhood) addBest(clique []int) ([]int, bool) {
	position := n.bestPosition()
	if position == noPosition {
		return clique, false
	}
	n.requireLink(position)
	return append(clique, n.neighbors[position]), true
}

// Add the best candidate repeatedly until there are none.
func (n *neighborhood) addAllBest(clique []int) []int {
	for grew := true; grew; {
		clique, grew = n.addBest(clique)
	}
	return clique
}

// startSource gives the starting points for each of a number of items.
type startSource struct {
	count  int
	starts func(n *neighborhood, item int) [][]int
}

// attempt is a starting point that is not part of a group known before its
// batch.
type attempt struct {
	firstStep []int
	// What it grew into.  This is nil if it is part of a clique found from the
	// same item, in which case it has not been checked against the known groups.
	clique []int
}

func copyIds(ids []int) []int {
	return append([]int(nil), ids...)
}

func anyContainsAll(groups [][]int, ids []int) bool {
	for i := len(groups) - 1; i >= 0; i-- {
		if containsAll(groups[i], ids) {
			return true
		}
	}
	return false
}

func tryStarts(n *neighborhood, starts [][]int, minKept int, known *knownGroups) []attempt {
	found := [][]int{}
	attempts := []attempt{}
	for _, start := range starts {
		n.start(start)
		firstStep, _ := n.addBest(start)
		if anyContainsAll(found, firstStep) {
			attempts = append(attempts, attempt{firstStep: firstStep})
			continue
		}
		if known.covers(0, len(known.groupDb.groups), firstStep) {
			continue
		}
		clique := n.addAllBest(copyIds(firstStep))
		if len(clique) >= minKept {
			found = append(found, clique)
			attempts = append(attempts, attempt{firstStep: firstStep, clique: clique})
		}
	}
	return attempts
}

// Add the cliques from a batch to the known groups, except those that turn out
// to be part of a group added before them.  Groups before alreadyChecked were
// known before the batch.
func acceptAttempts(n *neighborhood, attempts []attempt, alreadyChecked int, minKept int, known *knownGroups) {
	for _, a := range attempts {
		if known.covers(alreadyChecked, len(known.groupDb.groups), a.firstStep) {
			continue
		}
		clique := a.clique
		if clique == nil {
			// The clique that this was part of has been dropped.
			if known.covers(0, alreadyChecked, a.firstStep) {
				continue
			}
			n.start(a.firstStep)
			clique = n.addAllBest(copyIds(a.firstStep))
		}
		if len(clique) >= minKept {
			known.add(clique)
		}
	}
}

// Grow a clique from each of the starting points in source, adding those of at
// least minKept nodes to groupDb.  Once a clique is found to be part of a known
// group, it is dropped.  This keeps the search fast, but means some cliques can
// be missed.
//
// The result is the same as growing them one at a time in order, whatever the
// number of threads.  This is possible because known groups affect only whether
// a clique is dropped, not how it grows.  A clique that is part of a known group
// was already part of it after its first step, so that is the only time to check.
//
// The progress function is called with the number of items done since last time.
func growCliques(db *NodeDb, source startSource, minKept int, groupDb *GroupDb, numThreads int, progress func(int)) {
	batchSize := 1
	if numThreads > 1 {
		batchSize = numThreads * itemsPerThread
		if batchSize > maxBatchSize {
			batchSize = maxBatchSize
		}
	}
	if numThreads > batchSize {
		numThreads = batchSize
	}
	known := newKnownGroups(db, groupDb)
	neighborhoods := make([]*neighborhood, numThreads)
	for i := range neighborhoods {
		neighborhoods[i] = newNeighborhood(db)
	}
	results := make([][]attempt, batchSize)
	for first := 0; first < source.count; first += batchSize {
		count := source.count - first
		if count > batchSize {
			count = batchSize
		}
		shareWork(numThreads, count, func(thread int, i int) {
			n := neighborhoods[thread]
			results[i] = tryStarts(n, source.starts(n, first+i), minKept, known)
		})
		alreadyChecked := len(groupDb.groups)
		for _, attempts := range results[:count] {
			acceptAttempts(neighborhoods[0], attempts, alreadyChecked, minKept, known)
		}
		progress(count)
	}
}

// Call work for each index below count, using several threads, and wait until
// all are done.
func shareWork(numThreads int, count int, work func(thread int, index int)) {
	if numThreads == 1 {
		for i := 0; i < count; i++ {
			work(0, i)
		}
		return
	}
	var next int64 = -1
	var wg sync.WaitGroup
	for thread := 0; thread < numThreads; thread++ {
		wg.Add(1)
		go func(thread int) {
			defer wg.Done()
			for i := int(atomic.AddInt64(&next, 1)); i < count; i = int(atomic.AddInt64(&next, 1)) {
				work(thread, i)
			}
		}(thread)
	}
	wg.Wait()
}
