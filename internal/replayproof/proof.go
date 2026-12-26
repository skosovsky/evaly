// Package replayproof carries already checked assessments across the import
// boundary from replay to evaly. Only the loader constructs a verified pair.
package replayproof

// Side is indexed by trial ID within one immutable experiment.
type Side[A any] struct {
	Assessments map[string]A
	Skips       map[string]string
}

// Pair is never a wire type. Its zero value is invalid.
type Pair[A, P any] struct {
	left, right Side[A]
	plan        []P
}

// Verified binds both inventories to the one checked plan.
func Verified[A, P any](left, right Side[A], plan []P) Pair[A, P] {
	return Pair[A, P]{left, right, plan}
}

// Inputs returns the retained measurement inputs.
func (p Pair[A, P]) Inputs() (Side[A], Side[A], []P) { return p.left, p.right, p.plan }
