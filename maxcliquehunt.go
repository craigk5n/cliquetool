package main

// Hunting for as large a clique as possible, for as long as there is time.
//
// Unlike findLargestClique, this never tries to prove that there is none larger.

import (
	"fmt"
	"math"
	"sync"
	"sync/atomic"
	"time"
)

// How many nodes to look at when first sampling a part, for each pair of nodes in
// it.  This doubles each time that every part has been sampled.
const partWork = 16
const maxDoublings = 20

// cliqueHunt is what the threads share.
type cliqueHunt struct {
	// The size of best, which can be checked without waiting for it.  This must be
	// first, as 32-bit computers need it to be aligned for atomic operations.
	size  int64
	db    *NodeDb
	parts *cliqueParts
	limit *deadline
	start time.Time
	// No clique can be larger than this.
	enough int
	// This protects best.
	mutex sync.Mutex
	best  []int
}

func newCliqueHunt(db *NodeDb, parts *cliqueParts, best []int, limit *deadline) *cliqueHunt {
	hunt := &cliqueHunt{
		size:   int64(len(best)),
		db:     db,
		parts:  parts,
		limit:  limit,
		start:  time.Now(),
		enough: parts.highestMost(),
		best:   best,
	}
	hunt.show(best)
	return hunt
}

func (hunt *cliqueHunt) shouldStop() bool {
	return atomic.LoadInt64(&hunt.size) >= int64(hunt.enough) || hunt.limit.hasPassed()
}

// Keep a clique if it is the largest so far.
func (hunt *cliqueHunt) record(clique []int) {
	if int64(len(clique)) <= atomic.LoadInt64(&hunt.size) {
		return
	}
	hunt.mutex.Lock()
	defer hunt.mutex.Unlock()
	if len(clique) <= len(hunt.best) {
		return
	}
	hunt.best = clique
	atomic.StoreInt64(&hunt.size, int64(len(clique)))
	hunt.show(clique)
}

func (hunt *cliqueHunt) show(clique []int) {
	fmt.Printf("Found a clique of %d nodes after %.1f s\n", len(clique), time.Since(hunt.start).Seconds())
	// With this, nothing is lost if the program is stopped early.  Names can have
	// spaces and commas in them.
	names := "Its nodes are:"
	for _, id := range hunt.parts.nodeIds(clique) {
		names += "\t" + hunt.db.nodes[id].externalName
	}
	debugMessage(names)
}

func (hunt *cliqueHunt) run(numThreads int, seed uint64) {
	first := hunt.parts.firstNeeded(len(hunt.best))
	if len(hunt.parts.order)-first > maxSampled {
		hunt.sampleEachPart(numThreads, seed)
	} else if matrix := hunt.parts.matrixToSample(len(hunt.best)); matrix != nil {
		hunt.sampleTogether(matrix, numThreads, seed)
	}
}

// Sample every node that is needed at once, on each thread.
func (hunt *cliqueHunt) sampleTogether(matrix *bitMatrix, numThreads int, seed uint64) {
	unlinked := newUnlinkedNodes(matrix, maxListed)
	shareWork(numThreads, numThreads, func(_ int, i int) {
		sampleCliques(unlinked, mixSeed(seed, uint64(i)), math.MaxInt64, hunt.enough, hunt.shouldStop, hunt.record)
	})
}

// Sample one part at a time, over and over.  Every clique is in one of them, so
// this reaches all of a graph that is too large to sample at once.
func (hunt *cliqueHunt) sampleEachPart(numThreads int, seed uint64) {
	sorted := hunt.parts.largestFirst()
	count := int64(len(sorted))
	var mutex sync.Mutex
	var next int64
	shareWork(numThreads, numThreads, func(_ int, _ int) {
		numbers := make([]int32, len(hunt.parts.order))
		for !hunt.shouldStop() {
			mutex.Lock()
			index := next
			next++
			mutex.Unlock()
			part := sorted[index%count]
			if int64(hunt.parts.most[part]) > atomic.LoadInt64(&hunt.size) {
				hunt.samplePart(part, index/count, mixSeed(seed, uint64(index)), numbers)
			}
		}
	})
}

func (hunt *cliqueHunt) samplePart(part int, round int64, seed uint64, numbers []int32) {
	matrix := newBitMatrix(hunt.parts.later, hunt.parts.later[part], numbers)
	if round > maxDoublings {
		round = maxDoublings
	}
	size := len(matrix.parts)
	work := partWork * int64(size) * int64(size) << uint(round)
	sampleCliques(newUnlinkedNodes(matrix, maxListed), seed, work, size, hunt.shouldStop, func(others []int) {
		// The node that the part is for links to all of them.
		hunt.record(append(append([]int{}, others...), part))
	})
}

// Make a seed for one thread that is unrelated to any other, and is not 0
// (splitmix64).
func mixSeed(seed uint64, thread uint64) uint64 {
	mixed := seed + (thread+1)*0x9e3779b97f4a7c15
	mixed = (mixed ^ mixed>>30) * 0xbf58476d1ce4e5b9
	mixed = (mixed ^ mixed>>27) * 0x94d049bb133111eb
	mixed ^= mixed >> 31
	if mixed == 0 {
		return 1
	}
	return mixed
}

// Look for as large a clique as possible until the time is up, or until one is as
// large as the number of links allows.  Returns the IDs of its nodes in order, and
// whether it is certain that there is none larger.
//
// For large graphs that are hard to search in full, this can find a larger one
// than findLargestClique would in the same time.  Each seed gives a different
// search, so it is worth trying again with another.  The result also depends on
// the number of threads and their speed.
func huntForClique(db *NodeDb, numThreads int, duration time.Duration, seed uint64) ([]int, bool) {
	limit := newDeadline(duration)
	parts := newCliqueParts(db)
	hunt := newCliqueHunt(db, parts, parts.growSimply(limit), limit)
	hunt.run(numThreads, seed)
	return parts.nodeIds(hunt.best), len(hunt.best) >= hunt.enough
}

// Hunt for a large clique, and print the names of its nodes.
func printHuntedClique(db *NodeDb, numThreads int, duration time.Duration) *GroupDb {
	ids, isProven := huntForClique(db, numThreads, duration, uint64(time.Now().UnixNano()))
	if isProven {
		fmt.Printf("The largest clique has %d nodes:\n", len(ids))
	} else {
		fmt.Printf("The largest clique found has %d nodes, but there may be a larger one:\n", len(ids))
	}
	return printClique(db, ids)
}
