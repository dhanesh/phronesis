//go:build race

package auth

// raceEnabled reports whether the test binary was built with -race.
// The race detector slows memory access several-fold, so wall-clock
// budgets in timing smoke tests are widened when it is on.
const raceEnabled = true
