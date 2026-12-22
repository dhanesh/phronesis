//go:build !race

package auth

// raceEnabled reports whether the test binary was built with -race.
const raceEnabled = false
