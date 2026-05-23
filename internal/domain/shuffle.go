package domain

import "math/rand/v2"

// Shuffle performs an in-place Fisher-Yates shuffle on xs using r.
// A nil r panics — callers must seed a *rand.Rand at startup.
func Shuffle[T any](r *rand.Rand, xs []T) {
	for i := len(xs) - 1; i > 0; i-- {
		j := r.IntN(i + 1)
		xs[i], xs[j] = xs[j], xs[i]
	}
}
