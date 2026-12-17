package httpd

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strings"
	"time"
)

// contentTypes is the complete list of file types the app serves from the
// embedded frontend build. It is explicit on purpose: the distroless image has
// no /etc/mime.types, every response carries nosniff, and a file of any other
// type in the build (a source map, say) makes loadStatic fail, which the
// build's tests catch before an image exists.
var contentTypes = map[string]string{
	".html":        "text/html; charset=utf-8",
	".js":          "text/javascript; charset=utf-8",
	".mjs":         "text/javascript; charset=utf-8",
	".css":         "text/css; charset=utf-8",
	".json":        "application/json",
	".webmanifest": "application/manifest+json",
	".txt":         "text/plain; charset=utf-8",
	".svg":         "image/svg+xml",
	".png":         "image/png",
	".jpg":         "image/jpeg",
	".jpeg":        "image/jpeg",
	".webp":        "image/webp",
	".ico":         "image/x-icon",
	".woff2":       "font/woff2",
}

const (
	cacheNever      = "no-store"
	cacheRevalidate = "no-cache"
	cacheImmutable  = "public, max-age=31536000, immutable"
)

// assetsDir is where Vite puts everything it builds, and only Vite: each file
// there has a content hash in its name, so it can be cached for ever. Files
// copied in from web/public keep their own names and are revalidated on every
// use, which is why web/public must not have an assets/ folder of its own
// (web/tests/build-policy.test.ts and the Dockerfile both stop that).
const assetsDir = "assets/"

// hashedName matches Vite's content-hashed output names, for example
// "assets/index-B7dQp_2k.js": name, a dash, exactly eight URL-safe characters,
// the extension. The shape alone cannot tell a hash from an eight-letter word
// ("my-pictures.png"), so it is not what decides the caching: loadStatic
// refuses a build in which anything under assets/ does NOT look like this,
// and the frontend build refuses a web/public/assets folder. Together they
// leave only Vite's own output there.
var hashedName = regexp.MustCompile(`^assets/(?:[^/]+/)*[^/]*-[A-Za-z0-9_-]{8}\.[a-z0-9]+$`)

type staticFile struct {
	data  []byte
	ctype string
	etag  string
	cache string
}

// static serves the embedded single-page app.
//
//	/assets/<hashed name>   immutable, one year (nothing else may be in assets/)
//	other files             revalidated with an ETag on every use
//	/ and client-side URLs  index.html, never stored
type static struct {
	files map[string]*staticFile // by URL path without the leading slash
	index *staticFile
}

// loadStatic reads the whole build into memory (it is small and already part
// of the binary) and prepares headers for each file.
func loadStatic(fsys fs.FS) (*static, error) {
	s := &static{files: make(map[string]*staticFile)}
	err := fs.WalkDir(fsys, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if name != "." && strings.HasPrefix(d.Name(), ".") {
			// Dotfiles (the .placeholder kept in git, Vite's .vite folder)
			// are never served.
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("%s: not a regular file", name)
		}
		ctype, ok := contentTypes[strings.ToLower(path.Ext(name))]
		if !ok {
			return fmt.Errorf("%s: file type is not on the list of served types", name)
		}
		data, err := fs.ReadFile(fsys, name)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(data)
		f := &staticFile{
			data:  data,
			ctype: ctype,
			etag:  `"` + hex.EncodeToString(sum[:16]) + `"`,
			cache: cacheRevalidate,
		}
		if strings.HasPrefix(name, assetsDir) {
			if !hashedName.MatchString(name) {
				return fmt.Errorf("%s: no content hash in the name; assets/ is cached for ever and holds "+
					"only Vite's hashed output (files from web/public belong outside assets/)", name)
			}
			f.cache = cacheImmutable
		}
		s.files[name] = f
		return nil
	})
	if err != nil {
		return nil, err
	}
	idx, ok := s.files["index.html"]
	if !ok {
		return nil, errors.New("index.html is missing (the frontend has not been built into this binary)")
	}
	// The entry page is what points at the hashed files, so it is never
	// stored: a new version is picked up on the next visit.
	idx.cache = cacheNever
	idx.etag = ""
	s.index = idx
	return s, nil
}

func (s *static) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		plainError(w, http.StatusMethodNotAllowed)
		return
	}
	name := strings.TrimPrefix(r.URL.Path, "/")
	if isAPIPath(name) {
		// The mux routes on the escaped path, this handler on the decoded
		// one. Whatever spelling got a request here, a path under /api never
		// gets the app shell (cleanPaths has already refused the encoded
		// slash that could do it and guardAPI every spelling but the plain
		// one; this is the last lock).
		fail(w, r, http.StatusNotFound, CodeNotFound)
		return
	}
	if name == "" {
		s.serve(w, r, s.index)
		return
	}
	if f, ok := s.files[name]; ok {
		s.serve(w, r, f)
		return
	}
	if !isAppRoute(name) {
		// A person who follows a link gets words they can read, never a bare
		// "not found": browsers say so with text/html in Accept. Scripts,
		// probes and a stale page asking for an old file do not, and keep the
		// plain 404. Nothing under assets/ is ever answered with a page.
		if !wantsPage(r) || strings.HasPrefix(name, assetsDir) {
			plainError(w, http.StatusNotFound)
			return
		}
		if trimmed := strings.TrimRight(name, "/"); trimmed != name && isAppRoute(trimmed) {
			// /tree/I28/ is /tree/I28 with a slash typed after it. The target
			// is a path of this site only: isAppRoute refused empty segments
			// (so no "//host"), and url.URL escapes whatever else is in it.
			to := url.URL{Path: "/" + trimmed, RawQuery: r.URL.RawQuery}
			w.Header().Set("Cache-Control", cacheNever)
			http.Redirect(w, r, to.String(), http.StatusPermanentRedirect)
			return
		}
		s.missing(w, r)
		return
	}
	// A URL of the single-page app (/person/…, /join): the app's router
	// takes over in the browser.
	s.serve(w, r, s.index)
}

// isAPIPath reports whether a decoded path (without its leading slash) is
// /api or below it, in any letter case.
func isAPIPath(name string) bool {
	first, _, _ := strings.Cut(name, "/")
	return strings.EqualFold(first, "api")
}

// isAppRoute reports whether a path that matched no file may be a client-side
// URL. Missing files must be real 404s (a stale page asking for an old script
// must not get HTML back), and probes for dotfiles or directories get nothing.
func isAppRoute(name string) bool {
	if strings.HasPrefix(name, assetsDir) || strings.HasSuffix(name, "/") {
		return false
	}
	segs := strings.Split(name, "/")
	for _, seg := range segs {
		if seg == "" || strings.HasPrefix(seg, ".") {
			return false
		}
	}
	return !strings.Contains(segs[len(segs)-1], ".")
}

// wantsPage reports whether the request is a browser asking for a page.
func wantsPage(r *http.Request) bool {
	return strings.Contains(r.Header.Get("Accept"), "text/html")
}

// missing answers 404 with the app itself, whose router shows the friendly
// "this page cannot be found" screen in the reader's language.
func (s *static) missing(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Content-Type", s.index.ctype)
	h.Set("Cache-Control", cacheNever)
	h.Del("ETag")
	w.WriteHeader(http.StatusNotFound)
	if r.Method != http.MethodHead {
		_, _ = w.Write(s.index.data)
	}
}

func (s *static) serve(w http.ResponseWriter, r *http.Request, f *staticFile) {
	h := w.Header()
	h.Set("Content-Type", f.ctype)
	h.Set("Cache-Control", f.cache)
	if f.etag != "" {
		h.Set("ETag", f.etag)
	}
	// ServeContent handles HEAD, Range and If-None-Match (304).
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(f.data))
}
