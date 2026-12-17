//go:build race

package media

// raceOn: the tests run under the race detector, whose shadow memory a
// data limit (RLIMIT_DATA) would refuse; the test binary's own child then
// runs without the hard limit (the real child, built without -race, keeps
// it).
const raceOn = true
