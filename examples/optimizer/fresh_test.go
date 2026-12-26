package main

import "testing"

func TestFreshSearch(t *testing.T) {
	// Arrange.
	first, second := Recipe{Offset: 1}, Recipe{Offset: 0}
	// Act.
	err := run("fresh", first, second, func(r Recipe) int { return r.Offset })
	// Assert.
	if err != nil {
		t.Fatal(err)
	}
}
