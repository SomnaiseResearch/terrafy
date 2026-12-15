//go:build !race

package policy

// raceEnabled is true when the tests run with the race detector, which
// slows them down; time limits scale with it.
const raceEnabled = false
