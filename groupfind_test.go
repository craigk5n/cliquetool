package main

import (
	"fmt"
	"sort"
	"sync"
	"testing"
)

// Create cliques of 10 nodes, each sharing 2 nodes with the next one.
func createOverlappingCliques(numCliques int) *NodeDb {
	nodeDb := initNodeDb()
	for i := 0; i < numCliques*8+2; i++ {
		createNode(&nodeDb, fmt.Sprintf("node%03d", i))
	}
	for c := 0; c < numCliques; c++ {
		for i := c * 8; i < c*8+10; i++ {
			for j := i + 1; j < c*8+10; j++ {
				addLink(&nodeDb, nodeDb.nodes[i].id, nodeDb.nodes[j].id)
			}
		}
	}
	return &nodeDb
}

func TestFindGroupsWithThreads(t *testing.T) {
	const numCliques = 6
	nodeDb := createOverlappingCliques(numCliques)
	for _, numThreads := range []int{1, 2, 4, 16} {
		// Repeat since the timing of the threads varies.
		for run := 0; run < 20; run++ {
			groupDb, err := findGroups(nodeDb, 3, 1, 0, numThreads)
			if err != nil {
				t.Fatal(err)
			}
			found := map[string]int{}
			for i := range groupDb.groups {
				ids := append([]int{}, groupDb.groups[i].ids...)
				sort.Ints(ids)
				found[fmt.Sprint(ids)]++
				if len(ids) != 10 {
					t.Errorf("%d threads: found a group of size %d", numThreads, len(ids))
				}
			}
			if len(found) != numCliques || len(groupDb.groups) != numCliques {
				t.Fatalf("%d threads: expected %d cliques but found %d (%d different)",
					numThreads, numCliques, len(groupDb.groups), len(found))
			}
		}
	}
}

func TestGenerateGroupIDWithThreads(t *testing.T) {
	const numThreads, idsPerThread = 8, 1000
	resetGroupNameGenerator()
	var wg sync.WaitGroup
	for i := 0; i < numThreads; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < idsPerThread; j++ {
				generateGroupID()
			}
		}()
	}
	wg.Wait()
	if id := generateGroupID(); id != numThreads*idsPerThread+1 {
		t.Errorf("expected ID %d but got %d", numThreads*idsPerThread+1, id)
	}
}
