package main

// Finding the largest clique.

import (
	"fmt"
	"math"
	"sort"
	"sync"
	"sync/atomic"
	"time"
)

// Sampling needs memory for the square of this.  At this limit, it is 32 MB.
const maxSampled = 16 * 1024

// Each has a different seed, and they are shared between the threads.
const numSamples = 8

// How many nodes each sample looks at, for each pair of nodes that could be in
// the largest part.  Small parts can be searched in full quickly anyway.
const sampleWork = 128

// deadline is when to give up.
type deadline struct {
	// This is zero if there is no limit.
	end time.Time
	// Not 0 if something has given up.
	used int32
}

func newDeadline(timeLimit time.Duration) *deadline {
	if timeLimit <= 0 {
		return &deadline{}
	}
	return &deadline{end: time.Now().Add(timeLimit)}
}

// Whatever calls this must give up if it returns true.
func (d *deadline) hasPassed() bool {
	if d.end.IsZero() || time.Now().Before(d.end) {
		return false
	}
	atomic.StoreInt32(&d.used, 1)
	return true
}

func (d *deadline) wasUsed() bool {
	return atomic.LoadInt32(&d.used) != 0
}

// Order nodes by repeatedly taking the one with the fewest links to those not
// yet taken.  This leaves few later nodes to try for each, even for hubs.
func fewestLinksFirst(db *NodeDb) []int {
	remaining := make([]int, len(db.nodes))
	most := 0
	for id := range db.nodes {
		for _, linked := range db.nodes[id].links {
			if linked != id {
				remaining[id]++
			}
		}
		if remaining[id] > most {
			most = remaining[id]
		}
	}
	// Nodes by number of remaining links.  A node is added again each time its
	// number drops, so it can also be in higher buckets that are out of date.
	buckets := make([][]int, most+1)
	for id, count := range remaining {
		buckets[count] = append(buckets[count], id)
	}
	taken := make([]bool, len(db.nodes))
	order := make([]int, 0, len(db.nodes))
	for fewest := 0; fewest < len(buckets); {
		last := len(buckets[fewest]) - 1
		if last < 0 {
			fewest++
			continue
		}
		id := buckets[fewest][last]
		buckets[fewest] = buckets[fewest][:last]
		if taken[id] {
			continue
		}
		taken[id] = true
		order = append(order, id)
		for _, linked := range db.nodes[id].links {
			if !taken[linked] {
				remaining[linked]--
				buckets[remaining[linked]] = append(buckets[remaining[linked]], linked)
			}
		}
		if fewest > 0 {
			fewest--
		}
	}
	return order
}

// cliqueParts is a graph split into a part for each node: the later nodes that
// it links to, in an order that keeps the parts small.  Every clique is in the
// part for its first node.
type cliqueParts struct {
	// The ID of the node for each part.
	order []int
	// The later nodes that each links to, as the numbers of their parts, highest
	// first.  Using these avoids going through every link of a hub repeatedly.
	later [][]int
	// The size of the largest clique that could include each node and any later
	// ones.
	most []int
}

func newCliqueParts(db *NodeDb) *cliqueParts {
	parts := &cliqueParts{order: fewestLinksFirst(db)}
	position := make([]int, len(db.nodes))
	parts.later = make([][]int, len(db.nodes))
	parts.most = make([]int, len(db.nodes))
	for i, id := range parts.order {
		position[id] = i
	}
	for i := len(parts.order) - 1; i >= 0; i-- {
		for _, linked := range db.nodes[parts.order[i]].links {
			if earlier := position[linked]; earlier < i {
				parts.later[earlier] = append(parts.later[earlier], i)
			}
		}
		// Everything later has already been added.
		parts.most[i] = 1 + len(parts.later[i])
	}
	return parts
}

// Does the node for a part link to the one for a later part?
func (parts *cliqueParts) linksToLater(part int, laterPart int) bool {
	later := parts.later[part]
	i := sort.Search(len(later), func(i int) bool { return later[i] <= laterPart })
	return i < len(later) && later[i] == laterPart
}

// Every part, starting with those that could have the largest cliques.
func (parts *cliqueParts) largestFirst() []int {
	sorted := make([]int, len(parts.order))
	for i := range sorted {
		sorted[i] = i
	}
	sort.SliceStable(sorted, func(i, j int) bool {
		return parts.most[sorted[i]] > parts.most[sorted[j]]
	})
	return sorted
}

// The first node that could be in a clique of more than size, or the number of
// nodes if there is none.  Anything before it is not needed to find one.
func (parts *cliqueParts) firstNeeded(size int) int {
	first := 0
	for first < len(parts.order) && parts.most[first] <= size {
		first++
	}
	return first
}

// Grow a clique from each node by adding the last one that links to it all.
// This is fast, and is often enough for sparse graphs.
func (parts *cliqueParts) growSimply(limit *deadline) []int {
	best := []int{}
	for _, part := range parts.largestFirst() {
		// There must be something to return, even if time is already up.
		mustStop := len(best) > 0 && limit.hasPassed()
		if parts.most[part] <= len(best) || mustStop {
			break
		}
		clique := []int{part}
		for _, other := range parts.later[part] {
			if parts.linksToAllLater(other, clique[1:]) {
				clique = append(clique, other)
			}
		}
		if len(clique) > len(best) {
			best = clique
		}
	}
	return best
}

func (parts *cliqueParts) linksToAllLater(part int, laterParts []int) bool {
	for _, laterPart := range laterParts {
		if !parts.linksToLater(part, laterPart) {
			return false
		}
	}
	return true
}

// The size of the largest clique that there could be.
func (parts *cliqueParts) highestMost() int {
	highest := 0
	for _, most := range parts.most {
		if most > highest {
			highest = most
		}
	}
	return highest
}

// The nodes that could be in a clique of more than size, or the last of them if
// there are too many to sample.  Returns nil if there are none.
func (parts *cliqueParts) matrixToSample(size int) *bitMatrix {
	first := parts.firstNeeded(size)
	if first == len(parts.order) {
		return nil
	}
	if len(parts.order)-first > maxSampled {
		first = len(parts.order) - maxSampled
	}
	toSample := make([]int, len(parts.order)-first)
	for i := range toSample {
		toSample[i] = first + i
	}
	return newBitMatrix(parts.later, toSample, make([]int32, len(parts.order)))
}

// The IDs of the nodes for some parts, in order.
func (parts *cliqueParts) nodeIds(clique []int) []int {
	ids := make([]int, len(clique))
	for i, part := range clique {
		ids[i] = parts.order[part]
	}
	sort.Ints(ids)
	return ids
}

// Look for a large clique quickly.  Returns the parts for its nodes.
func (parts *cliqueParts) sample(numThreads int, limit *deadline) []int {
	best := parts.growSimply(limit)
	matrix := parts.matrixToSample(len(best))
	if matrix == nil {
		return best
	}
	unlinked := newUnlinkedNodes(matrix, maxListed)
	enough := parts.highestMost()
	maxWork := sampleWork * int64(enough) * int64(enough)
	samples := make([][]int, numSamples)
	if numThreads > numSamples {
		numThreads = numSamples
	}
	shareWork(numThreads, numSamples, func(_ int, i int) {
		samples[i] = sampleCliques(unlinked, uint64(i+1), maxWork, enough, limit.hasPassed, nil)
	})
	for _, ids := range samples {
		if len(ids) > len(best) {
			best = ids
		}
	}
	return best
}

// partSearch is a search of many parts for a clique of more than size nodes.
type partSearch struct {
	// The earliest part with a larger clique so far.  This must be first, as
	// 32-bit computers need it to be aligned for atomic operations.
	earliest int64
	parts    *cliqueParts
	size     int
	limit    *deadline
	// This protects found, which is from the earliest part.
	mutex sync.Mutex
	found []int
}

// Search one part.  Returns false if there is no need to search later ones.
func (search *partSearch) run(part int, p *prover, numbers []int32) bool {
	shouldStop := func() bool {
		return atomic.LoadInt64(&search.earliest) < int64(part) || search.limit.hasPassed()
	}
	if shouldStop() {
		return false
	}
	matrix := newBitMatrix(search.parts.later, search.parts.later[part], numbers)
	// The node that the part is for is always in the clique too.
	found := p.findLarger(matrix, search.size-1, shouldStop)
	if found == nil {
		return true
	}
	search.mutex.Lock()
	defer search.mutex.Unlock()
	if int64(part) < atomic.LoadInt64(&search.earliest) {
		search.found = append(found, part)
		atomic.StoreInt64(&search.earliest, int64(part))
	}
	return true
}

// Find the largest clique in the first part, starting from the one given, that
// has one of more than size nodes.  Returns that part and the parts for the nodes
// in the clique, or nil if there is none.
func (parts *cliqueParts) findLarger(first int, size int, numThreads int, limit *deadline) (int, []int) {
	toSearch := []int{}
	for part := first; part < len(parts.order); part++ {
		if parts.most[part] > size {
			toSearch = append(toSearch, part)
		}
	}
	search := &partSearch{parts: parts, size: size, limit: limit, earliest: math.MaxInt64}
	var next int64 = -1
	shareWork(numThreads, numThreads, func(_ int, _ int) {
		p := &prover{}
		numbers := make([]int32, len(parts.order))
		for {
			i := int(atomic.AddInt64(&next, 1))
			if i >= len(toSearch) || !search.run(toSearch[i], p, numbers) {
				return
			}
		}
	})
	return int(search.earliest), search.found
}

// Find the largest clique, or one of them if there are several.  Returns the IDs
// of its nodes in order, and whether it is certain that there is none larger.
//
// For some graphs this takes longer than anyone could wait, so a time limit can
// be given.  If that is 0, there is none, and the result is always the same,
// whatever the number of threads.
func findLargestClique(db *NodeDb, numThreads int, timeLimit time.Duration) ([]int, bool) {
	limit := newDeadline(timeLimit)
	parts := newCliqueParts(db)
	best := parts.sample(numThreads, limit)
	fmt.Printf("Found a clique of %d nodes\n", len(best))
	// Use the earliest part with a larger clique, even if another thread finds
	// one in a later part sooner, then continue from there.  This keeps the
	// result the same.
	for first := 0; ; {
		part, larger := parts.findLarger(first, len(best), numThreads, limit)
		if larger == nil {
			break
		}
		best = larger
		fmt.Printf("Found a clique of %d nodes\n", len(best))
		first = part + 1
	}
	isProven := !limit.wasUsed() || len(best) >= parts.highestMost()
	return parts.nodeIds(best), isProven
}

// Find the largest clique, and print the names of its nodes.
func printLargestClique(db *NodeDb, numThreads int, timeLimit time.Duration) *GroupDb {
	ids, isProven := findLargestClique(db, numThreads, timeLimit)
	if isProven {
		fmt.Printf("The largest clique has %d nodes:\n", len(ids))
	} else {
		fmt.Printf("Out of time. The largest clique found has %d nodes, but there may be a larger one:\n", len(ids))
	}
	return printClique(db, ids)
}

// Print the names of the nodes in a clique, and make it the only group.
func printClique(db *NodeDb, ids []int) *GroupDb {
	for _, id := range ids {
		fmt.Println(db.nodes[id].externalName)
	}
	return &GroupDb{groups: []Group{{groupName: "cliquetoolMax", ids: ids}}}
}
