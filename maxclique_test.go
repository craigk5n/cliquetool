package main

import (
	"math/rand"
	"reflect"
	"testing"
	"time"
)

// The size of the largest clique that includes only these nodes, in the plainest
// way.
func largestPlainly(db *NodeDb, ids []int) int {
	largest := 0
	for i, id := range ids {
		linked := []int{}
		for _, other := range ids[i+1:] {
			if nodeLinksTo(*db, id, other) {
				linked = append(linked, other)
			}
		}
		if size := 1 + largestPlainly(db, linked); size > largest {
			largest = size
		}
	}
	return largest
}

func checkClique(t *testing.T, db *NodeDb, ids []int) {
	t.Helper()
	for i, id := range ids {
		for _, other := range ids[:i] {
			if id == other || !nodeLinksTo(*db, id, other) {
				t.Fatalf("%v is not a clique", ids)
			}
		}
	}
}

func TestFindLargestClique(t *testing.T) {
	random := rand.New(rand.NewSource(4))
	for _, size := range []int{1, 2, 10, 30} {
		for _, density := range []float64{0, 0.1, 0.4, 0.7} {
			db := createRandomGraph(random, size, density)
			// This means nothing, but the input can have it.
			addLink(db, 0, 0)
			all := make([]int, size)
			for i := range all {
				all[i] = i
			}
			ids, isProven := findLargestClique(db, 2, 0)
			checkClique(t, db, ids)
			if expected := largestPlainly(db, all); len(ids) != expected || !isProven {
				t.Errorf("%d nodes, density %f: expected %d but got %d", size, density, expected, len(ids))
			}
		}
	}
}

// A hub must not make this slow, or change what it finds.
func TestFindLargestCliqueWithHub(t *testing.T) {
	random := rand.New(rand.NewSource(7))
	db := createRandomGraph(random, 2000, 0)
	for id := 1; id < len(db.nodes); id++ {
		addLink(db, 0, id)
		addLink(db, id, 1+random.Intn(len(db.nodes)-1))
	}
	for _, id := range []int{5, 50, 500, 1500} {
		for _, other := range []int{5, 50, 500, 1500} {
			if id < other {
				addLink(db, id, other)
			}
		}
	}
	ids, isProven := findLargestClique(db, 2, 0)
	checkClique(t, db, ids)
	if len(ids) != 5 || !isProven {
		t.Errorf("expected the hub and 4 others but got %v", ids)
	}
}

// Skip the sampling, which usually finds the answer first.
func TestFindLargerWithThreads(t *testing.T) {
	random := rand.New(rand.NewSource(5))
	for _, density := range []float64{0.3, 0.6, 0.85} {
		db := createRandomGraph(random, 66, density)
		largest, _ := findLargestClique(db, 1, 0)
		parts := newCliqueParts(db)
		var expected []int
		for _, numThreads := range []int{1, 2, 5} {
			best := []int{0}
			part := -1
			for larger := best; larger != nil; {
				best = larger
				part, larger = parts.findLarger(part+1, len(best), numThreads, newDeadline(0))
			}
			ids := []int{}
			for _, part := range best {
				ids = append(ids, parts.order[part])
			}
			checkClique(t, db, ids)
			if expected == nil {
				expected = best
			}
			if len(best) != len(largest) || !reflect.DeepEqual(best, expected) {
				t.Errorf("density %f, %d threads: expected %v but got %v", density, numThreads, expected, best)
			}
		}
	}
}

func TestFindLargestCliqueWithTimeLimit(t *testing.T) {
	db := createRandomGraph(rand.New(rand.NewSource(6)), 200, 0.9)
	ids, isProven := findLargestClique(db, 2, time.Millisecond)
	checkClique(t, db, ids)
	if isProven || len(ids) < 3 {
		t.Errorf("expected an unproven clique but got %v", ids)
	}
}

// Every step takes a long time for this, so each must watch the time.
func TestTimeLimitWithLargeDenseGraph(t *testing.T) {
	db := createRandomGraph(rand.New(rand.NewSource(9)), 1000, 0.99)
	start := time.Now()
	ids, _ := findLargestClique(db, 2, time.Millisecond)
	// This would be far longer without any limit.
	if elapsed := time.Since(start); elapsed > 20*time.Second {
		t.Errorf("took %v", elapsed)
	}
	checkClique(t, db, ids)
}
