package domain

import (
	"math/rand/v2"
	"reflect"
	"sort"
	"testing"
)

func TestShufflePermutes(t *testing.T) {
	r := rand.New(rand.NewPCG(42, 1024))
	xs := []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10}
	original := append([]int(nil), xs...)

	Shuffle(r, xs)

	if reflect.DeepEqual(xs, original) {
		t.Fatal("Shuffle produced identical order (extremely unlikely with this seed; possible bug)")
	}

	sort.Ints(xs)
	sort.Ints(original)
	if !reflect.DeepEqual(xs, original) {
		t.Fatalf("Shuffle changed multiset of elements: %v vs %v", xs, original)
	}
}

func TestShuffleDeterministicWithSameSeed(t *testing.T) {
	a := []string{"a", "b", "c", "d", "e", "f", "g", "h"}
	b := append([]string(nil), a...)

	Shuffle(rand.New(rand.NewPCG(7, 7)), a)
	Shuffle(rand.New(rand.NewPCG(7, 7)), b)

	if !reflect.DeepEqual(a, b) {
		t.Errorf("same seed produced different orders: %v vs %v", a, b)
	}
}

func TestShuffleEmpty(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	var xs []int
	Shuffle(r, xs)
	if len(xs) != 0 {
		t.Errorf("expected empty slice, got %v", xs)
	}
}

func TestShuffleSingle(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	xs := []int{42}
	Shuffle(r, xs)
	if !reflect.DeepEqual(xs, []int{42}) {
		t.Errorf("single-element shuffle changed contents: %v", xs)
	}
}
