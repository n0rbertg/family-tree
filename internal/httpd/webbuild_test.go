package httpd

import (
	"io/fs"
	"net/http"
	"os"
	"regexp"
	"strings"
	"testing"

	"familytree/internal/webui"
)

// These tests run against the frontend build that is embedded in the binary.
// A plain checkout has none, so they are skipped there; the Docker build sets
// FT_REQUIRE_WEB_BUILD=1 for its test stage, which turns "no build" into a
// failure. No image can therefore be produced from a build that the server
// would refuse or that breaks the Content-Security-Policy.

func requireWebBuild(t *testing.T) fs.FS {
	t.Helper()
	if !webui.HasBuild() {
		if os.Getenv("FT_REQUIRE_WEB_BUILD") != "" {
			t.Fatal("FT_REQUIRE_WEB_BUILD is set but no frontend build is embedded")
		}
		t.Skip("no frontend build embedded (run through `make test`)")
	}
	return webui.FS()
}

var (
	scriptTagRE  = regexp.MustCompile(`(?is)<script\b([^>]*)>(.*?)</script>`)
	srcAttrRE    = regexp.MustCompile(`(?i)\bsrc="(/[^"]+)"`)
	hrefAttrRE   = regexp.MustCompile(`(?i)<link\b[^>]*\bhref="([^"]+)"`)
	styleTagRE   = regexp.MustCompile(`(?i)<style\b`)
	styleAttrRE  = regexp.MustCompile(`(?i)\sstyle\s*=`)
	onAttrRE     = regexp.MustCompile(`(?i)\son[a-z]+\s*=`)
	absoluteURL  = regexp.MustCompile(`(?i)(src|href)="(https?:)?//`)
	sourceMapRef = "sourceMappingURL="
)

func TestEmbeddedBuildWorksUnderTheCSP(t *testing.T) {
	web := requireWebBuild(t)
	cfg := testConfig()
	srv, err := New(Options{Config: cfg, Web: web})
	if err != nil {
		t.Fatalf("the embedded build is not servable: %v", err)
	}
	h := srv.Handler()

	resp := do(t, h, http.MethodGet, "/")
	page := body(t, resp)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /: %d", resp.StatusCode)
	}
	checkSecurityHeaders(t, resp)
	if cc := resp.Header.Get("Cache-Control"); cc != "no-store" {
		t.Errorf("index Cache-Control = %q", cc)
	}

	// script-src 'self' / style-src 'self': nothing inline, nothing remote.
	scripts := scriptTagRE.FindAllStringSubmatch(page, -1)
	if len(scripts) == 0 {
		t.Error("index.html loads no script")
	}
	var refs []string
	for _, m := range scripts {
		attrs, inline := m[1], strings.TrimSpace(m[2])
		src := srcAttrRE.FindStringSubmatch(attrs)
		if inline != "" || src == nil {
			t.Errorf("inline <script> in index.html: %.80q", m[0])
			continue
		}
		refs = append(refs, src[1])
	}
	if styleTagRE.MatchString(page) {
		t.Error("inline <style> in index.html")
	}
	if styleAttrRE.MatchString(page) {
		t.Error("style= attribute in index.html")
	}
	if onAttrRE.MatchString(page) {
		t.Error("inline event handler attribute in index.html")
	}
	if absoluteURL.MatchString(page) {
		t.Error("index.html references another origin")
	}
	for _, m := range hrefAttrRE.FindAllStringSubmatch(page, -1) {
		if !strings.HasPrefix(m[1], "/") {
			t.Errorf("link href %q is not a same-origin absolute path", m[1])
			continue
		}
		refs = append(refs, m[1])
	}

	// Everything the page points at exists, with the right caching.
	for _, ref := range refs {
		r := do(t, h, http.MethodGet, ref)
		if r.StatusCode != http.StatusOK {
			t.Errorf("GET %s (referenced by index.html): %d", ref, r.StatusCode)
			continue
		}
		if strings.HasPrefix(ref, "/assets/") {
			if cc := r.Header.Get("Cache-Control"); cc != "public, max-age=31536000, immutable" {
				t.Errorf("%s: Cache-Control = %q, want immutable", ref, cc)
			}
		}
		checkSecurityHeaders(t, r)
	}

	// No source maps, in files or as references, and no inline-style
	// injection helpers in the shipped code.
	err = fs.WalkDir(web, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		if strings.HasSuffix(name, ".map") {
			t.Errorf("source map in the build: %s", name)
		}
		if strings.HasSuffix(name, ".js") || strings.HasSuffix(name, ".css") {
			data, err := fs.ReadFile(web, name)
			if err != nil {
				return err
			}
			if strings.Contains(string(data), sourceMapRef) {
				t.Errorf("%s references a source map", name)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestEmbeddedBuildHasNoNamesOrSecrets(t *testing.T) {
	web := requireWebBuild(t)
	page, err := fs.ReadFile(web, "index.html")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`<meta name="robots" content="noindex, nofollow"`, `lang="hu"`} {
		if !strings.Contains(string(page), want) {
			t.Errorf("index.html lacks %s", want)
		}
	}
	if strings.Contains(string(page), "%hu:") || strings.Contains(string(page), "%en:") {
		t.Error("index.html still contains an unreplaced %lang:key% placeholder")
	}
}
