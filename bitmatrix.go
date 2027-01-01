package main

// Sets of small numbers stored as bits, and a graph stored that way.

import "math/bits"

func setBit(set []uint64, i int) {
	set[i/64] |= 1 << (uint(i) % 64)
}

func clearBit(set []uint64, i int) {
	set[i/64] &^= 1 << (uint(i) % 64)
}

// The first number in a set, or -1 if it is empty.
func firstBit(set []uint64) int {
	for i, word := range set {
		if word != 0 {
			return i*64 + bits.TrailingZeros64(word)
		}
	}
	return -1
}

// bitMatrix has some of the nodes of a graph, numbered from 0, and which of them
// are linked.
type bitMatrix struct {
	// The part that each number stands for.
	parts []int
	// The number of words in a row.
	words int
	// A row of bits for each node, for the nodes it links to.
	rows []uint64
}

// Create a matrix for the first nodes of these parts.  The later slice has the
// later nodes that each links to.  The numbers slice is space to use, with a 0
// for each part.  It is left the same.
func newBitMatrix(later [][]int, parts []int, numbers []int32) *bitMatrix {
	m := &bitMatrix{parts: parts, words: (len(parts) + 63) / 64}
	m.rows = make([]uint64, len(parts)*m.words)
	for i, part := range parts {
		numbers[part] = int32(i + 1)
	}
	for i, part := range parts {
		for _, linked := range later[part] {
			if number := int(numbers[linked]); number != 0 {
				setBit(m.row(i), number-1)
				setBit(m.row(number-1), i)
			}
		}
	}
	for _, part := range parts {
		numbers[part] = 0
	}
	return m
}

func (m *bitMatrix) row(i int) []uint64 {
	return m.rows[i*m.words : (i+1)*m.words]
}

// A set of every number.
func (m *bitMatrix) all() []uint64 {
	set := make([]uint64, m.words)
	for i := range m.parts {
		setBit(set, i)
	}
	return set
}
