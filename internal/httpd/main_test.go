package httpd

import (
	"os"
	"testing"

	"familytree/internal/media"
)

// The test binary is also the photo decoding child of the API tests:
// started with FT_HTTPD_TEST_CHILD=1 and "decode" it runs media.ChildMain
// as "familytree decode" does in the container.
func TestMain(m *testing.M) {
	if os.Getenv("FT_HTTPD_TEST_CHILD") == "1" && len(os.Args) > 1 && os.Args[1] == "decode" {
		os.Exit(media.ChildMain(os.Args[2:], os.Stdin, os.Stdout, os.Stderr))
	}
	os.Exit(m.Run())
}

// testChild is the test binary as decode child.
func testChild() media.ChildOptions {
	o := media.ChildOptions{Command: []string{os.Args[0], "decode"}, Env: []string{"FT_HTTPD_TEST_CHILD=1"}}
	if raceOn {
		o.Soft, o.Hard = -1, -1
	}
	return o
}
