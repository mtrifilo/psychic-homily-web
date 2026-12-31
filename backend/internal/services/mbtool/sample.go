package mbtool

import (
	"math/rand/v2"
	"slices"
)

// DrawSample takes half of a sample from each of two groups, so each gets an
// error rate of its own. A group too small for its half leaves the rest to the
// other. One seed gives one draw, whatever the order of the groups' members.
func DrawSample[T any](first, second []T, id func(T) uint, seed uint64, size int) []T {
	random := rand.New(rand.NewPCG(seed, 0))
	shuffled := func(group []T) []T {
		group = slices.Clone(group)
		slices.SortFunc(group, func(a, b T) int { return int(id(a)) - int(id(b)) })
		random.Shuffle(len(group), func(i, j int) { group[i], group[j] = group[j], group[i] })
		return group
	}
	first, second = shuffled(first), shuffled(second)
	fromFirst := min(len(first), max(size/2, size-len(second)))
	fromSecond := min(len(second), size-fromFirst)
	return slices.Concat(first[:fromFirst], second[:fromSecond])
}
