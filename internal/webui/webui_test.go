package webui

import (
	"io/fs"
	"os"
	"testing"
)

func TestFSIsUsable(t *testing.T) {
	entries, err := fs.ReadDir(FS(), ".")
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	if len(entries) == 0 {
		t.Fatal("embedded dist is empty; even a plain checkout has the placeholder")
	}
	if os.Getenv("FT_REQUIRE_WEB_BUILD") != "" && !HasBuild() {
		t.Fatal("FT_REQUIRE_WEB_BUILD is set but index.html is not embedded")
	}
	t.Logf("frontend build embedded: %v (%d entries at the root)", HasBuild(), len(entries))
}
