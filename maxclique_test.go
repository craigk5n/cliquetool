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

func TestHuntForClique(t *testing.T) {
	random := rand.New(rand.NewSource(11))
	for _, density := range []float64{0.3, 0.6, 0.85} {
		db := createRandomGraph(random, 70, density)
		expected, _ := findLargestClique(db, 2, 0)
		for _, numThreads := range []int{1, 3} {
			ids, _ := huntForClique(db, numThreads, 300*time.Millisecond, 0)
			checkClique(t, db, ids)
			if len(ids) != len(expected) {
				t.Errorf("density %f: expected %d nodes but got %d", density, len(expected), len(ids))
			}
		}
	}
}

func TestHuntStopsOnceNothingLargerIsPossible(t *testing.T) {
	start := time.Now()
	for _, size := range []int{0, 1, 90} {
		db := createRandomGraph(rand.New(rand.NewSource(12)), size, 1)
		ids, isProven := huntForClique(db, 3, 10*time.Minute, 1)
		if len(ids) != size || !isProven {
			t.Errorf("expected all %d nodes but got %d", size, len(ids))
		}
	}
	// No thread could find enough by itself here, so each must notice that there is
	// already enough.
	db := createRandomGraph(rand.New(rand.NewSource(13)), 60, 0.5)
	parts := newCliqueParts(db)
	for _, together := range []bool{false, true} {
		hunt := newCliqueHunt(db, parts, []int{0}, newDeadline(10*time.Minute))
		hunt.size = int64(hunt.enough)
		if together {
			hunt.sampleTogether(parts.matrixToSample(1), 4, 1)
		} else {
			hunt.sampleEachPart(4, 1)
		}
	}
	if elapsed := time.Since(start); elapsed > 5*time.Minute {
		t.Errorf("took %v", elapsed)
	}
}

func TestShortHuntStillGivesClique(t *testing.T) {
	db := createRandomGraph(rand.New(rand.NewSource(14)), 300, 0.9)
	ids, isProven := huntForClique(db, 2, time.Millisecond, 3)
	checkClique(t, db, ids)
	if isProven || len(ids) < 3 {
		t.Errorf("expected an unproven clique but got %v", ids)
	}
}

// The limit is only for speed and memory, so it must not change the result.
func TestSampleWithAndWithoutLists(t *testing.T) {
	db := createRandomGraph(rand.New(rand.NewSource(15)), 150, 0.8)
	matrix := newCliqueParts(db).matrixToSample(0)
	never := func() bool { return false }
	sample := func(maxListed int) []int {
		return sampleCliques(newUnlinkedNodes(matrix, maxListed), 9, 2000000, 150, never, nil)
	}
	if listed, unlisted := sample(150), sample(149); !reflect.DeepEqual(listed, unlisted) {
		t.Errorf("%v with lists but %v without", listed, unlisted)
	}
}

func TestSampleEachPart(t *testing.T) {
	random := rand.New(rand.NewSource(16))
	for _, density := range []float64{0.3, 0.6, 0.85} {
		db := createRandomGraph(random, 70, density)
		expected, _ := findLargestClique(db, 2, 0)
		parts := newCliqueParts(db)
		hunt := newCliqueHunt(db, parts, []int{0}, newDeadline(300*time.Millisecond))
		hunt.sampleEachPart(3, 2)
		ids := parts.nodeIds(hunt.best)
		checkClique(t, db, ids)
		if len(ids) != len(expected) {
			t.Errorf("density %f: expected %d nodes but got %d", density, len(expected), len(ids))
		}
	}
}

// The clique is among the nodes with the fewest links, so it is not in the part of
// the graph that could be sampled at once.
func TestHuntFindsCliqueAnywhereInLargeGraph(t *testing.T) {
	const cliqueSize = 12
	const coreSize = maxSampled + 100
	db := createRandomGraph(rand.New(rand.NewSource(17)), cliqueSize+coreSize, 0)
	// Only odd and even nodes are linked, so there are no triangles.
	for i := 0; i < coreSize; i++ {
		for offset := 1; offset < 16; offset += 2 {
			addLink(db, cliqueSize+i, cliqueSize+(i+offset)%coreSize)
		}
	}
	expected := []int{}
	for id := 0; id < cliqueSize; id++ {
		for other := 0; other < id; other++ {
			addLink(db, id, other)
		}
		// These mislead the simple way to grow a clique.
		addLink(db, id, cliqueSize+id*50)
		expected = append(expected, id)
	}
	if grown := newCliqueParts(db).growSimply(newDeadline(0)); len(grown) >= cliqueSize {
		t.Errorf("this graph is too easy")
	}
	if ids, _ := huntForClique(db, 2, 3*time.Second, 1); !reflect.DeepEqual(ids, expected) {
		t.Errorf("expected %v but got %v", expected, ids)
	}
}
