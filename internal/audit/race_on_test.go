//go:build race

package audit

// raceEnabled reports whether the test binary was built with -race,
// which slows memory and channel operations several-fold.
const raceEnabled = true
