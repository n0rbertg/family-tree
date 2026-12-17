// Package buildinfo holds values injected at link time.
package buildinfo

// Version identifies the build. The Makefile sets it to the git short SHA
// (with "-dirty" when the tree has uncommitted changes) through
//
//	-ldflags "-X familytree/internal/buildinfo.Version=<value>"
//
// A plain "go build" leaves it at "dev".
var Version = "dev"
