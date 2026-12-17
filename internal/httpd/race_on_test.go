//go:build race

package httpd

// raceOn: the tests run under the race detector. The test binary is then
// also the photo decoding child, and the race detector's shadow memory
// would not fit under the child's data limit: the child runs without its
// memory limits (internal/media tests the limits with the real program).
const raceOn = true
