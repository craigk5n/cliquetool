package main

import (
	"fmt"
	"math/rand"
	"reflect"
	"testing"
)

// Create a graph with roughly the specified fraction of the possible links.
func createRandomGraph(random *rand.Rand, size int, density float64) *NodeDb {
	nodeDb := initNodeDb()
	for i := 0; i < size; i++ {
		createNode(&nodeDb, fmt.Sprintf("node%03d", i))
	}
	for i := 0; i < size; i++ {
		for j := 0; j < i; j++ {
			if random.Float64() < density {
				addLink(&nodeDb, i, j)
			}
		}
	}
	return &nodeDb
}

// Choose the best node to add to a clique in the plainest way.
func bestCandidatePlainly(db *NodeDb, clique []int) int {
	candidates := Group{}
	for _, id := range db.nodes[clique[0]].links {
		if !isInArray(clique, id) && countLinksFromGroupToNode(db, &Group{ids: clique}, id) == len(clique) {
			candidates.ids = append(candidates.ids, id)
		}
	}
	best, most := -1, 0
	for _, id := range candidates.ids {
		links := countLinksFromGroupToNode(db, &candidates, id)
		if best < 0 || links > most ||
			(links == most && len(db.nodes[id].links) < len(db.nodes[best].links)) {
			best, most = id, links
		}
	}
	return best
}

// Find cliques one at a time, looking through every known group at each step.
func findPlainly(db *NodeDb, minSize int) [][]int {
	found := [][]int{}
	for id := range db.nodes {
		if len(db.nodes[id].links) < minSize {
			continue
		}
		for _, linked := range db.nodes[id].links {
			clique := []int{id, linked}
			isKnown := false
			for best := bestCandidatePlainly(db, clique); best >= 0 && !isKnown; best = bestCandidatePlainly(db, clique) {
				clique = append(clique, best)
				isKnown = anyContainsAll(found, clique)
			}
			if !isKnown && len(clique) > 2 {
				found = append(found, clique)
			}
		}
	}
	return found
}

func idsOf(groupDb *GroupDb) [][]int {
	ids := [][]int{}
	for i := range groupDb.groups {
		ids = append(ids, groupDb.groups[i].ids)
	}
	return ids
}

func TestFindGroupsIsTheSameAsOneAtATime(t *testing.T) {
	random := rand.New(rand.NewSource(1))
	for _, test := range []struct {
		size     int
		density  float64
		minSizes []int
	}{
		{12, 0.5, []int{1, 3, 5}},
		{40, 0.15, []int{1, 3, 5}},
		{40, 0.4, []int{1, 3, 5}},
		{60, 0.25, []int{3}},
		// Most nodes have more neighbors than there are bits in a word.
		{75, 0.9, []int{5}},
	} {
		db := createRandomGraph(random, test.size, test.density)
		for _, minSize := range test.minSizes {
			expected := GroupDb{}
			for _, ids := range findPlainly(db, minSize) {
				expected.groups = append(expected.groups, Group{ids: ids})
			}
			sortGroupDb(&expected)
			for _, numThreads := range []int{1, 2, 3, 300} {
				groupDb, err := findGroups(db, minSize, 1, 0, numThreads)
				if err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(idsOf(groupDb), idsOf(&expected)) {
					t.Errorf("%d nodes, minSize %d, %d threads: wrong groups", test.size, minSize, numThreads)
				}
			}
		}
	}
}

func TestKnownGroupsIsTheSameAsCheckingEveryGroup(t *testing.T) {
	random := rand.New(rand.NewSource(2))
	db := createRandomGraph(random, 12, 0)
	groupDb := GroupDb{}
	known := newKnownGroups(db, &groupDb)
	for i := 0; i < 30; i++ {
		known.add(random.Perm(12)[:4+random.Intn(5)])
	}
	for i := 0; i < 500; i++ {
		ids := random.Perm(12)[:1+random.Intn(4)]
		for _, limits := range [][2]int{{0, 30}, {0, 10}, {10, 30}, {30, 30}} {
			expected := anyContainsAll(idsOf(&groupDb)[limits[0]:limits[1]], ids)
			if known.covers(limits[0], limits[1], ids) != expected {
				t.Fatalf("expected %v for %v in groups %v", expected, ids, limits)
			}
		}
	}
}

func TestANodeLinkedToItselfIsNotAddedTwice(t *testing.T) {
	nodeDb := initNodeDb()
	for _, name := range []string{"a", "b", "c"} {
		createNode(&nodeDb, name)
	}
	for _, link := range [][2]int{{0, 0}, {0, 1}, {1, 1}, {1, 2}, {0, 2}} {
		addLink(&nodeDb, link[0], link[1])
	}
	groupDb, err := findGroups(&nodeDb, 1, 0, 0, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(groupDb.groups) != 1 || len(groupDb.groups[0].ids) != 3 || groupHasDuplicates(&groupDb.groups[0]) {
		t.Errorf("expected one group of 3 but found %v", idsOf(groupDb))
	}
}

func TestRowsNeedNotBeStored(t *testing.T) {
	random := rand.New(rand.NewSource(3))
	for _, density := range []float64{0.2, 0.5, 0.9} {
		db := createRandomGraph(random, 100, density)
		stored, unstored := newNeighborhood(db), newNeighborhood(db)
		unstored.maxStored = 0
		for id := range db.nodes {
			for _, linked := range db.nodes[id].links {
				stored.start([]int{id, linked})
				unstored.start([]int{id, linked})
				expected := stored.addAllBest([]int{id, linked})
				if clique := unstored.addAllBest([]int{id, linked}); !reflect.DeepEqual(clique, expected) {
					t.Fatalf("expected %v but got %v", expected, clique)
				}
			}
		}
	}
}

func TestANodeWithManyLinksDoesNotUseMuchMemory(t *testing.T) {
	db := initNodeDb()
	for i := 0; i <= maxStored+1; i++ {
		createNode(&db, fmt.Sprintf("node%d", i))
		if i > 0 {
			// The same as addLink, which is slow for so many.
			db.nodes[0].links = append(db.nodes[0].links, i)
			db.nodes[i].links = []int{0}
		}
	}
	n := newNeighborhood(&db)
	n.start([]int{0})
	if clique := n.addAllBest([]int{0}); !reflect.DeepEqual(clique, []int{0, 1}) {
		t.Errorf("wrong clique %v", clique)
	}
	if len(n.rows) > maxStored {
		t.Errorf("used %d words", len(n.rows))
	}
}
