package httpd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"
)

// newAPIServer is newTestServer with routes of the test's own, registered
// the way routes.go registers the real ones.
func newAPIServer(t *testing.T, register func(s *Server, mux *http.ServeMux)) (*Server, *syncBuffer) {
	t.Helper()
	srv, logs := newTestServer(t)
	mux := http.NewServeMux()
	srv.routes(mux)
	register(srv, mux)
	srv.handler = srv.chain(mux)
	return srv, logs
}

func withBody(body string) reqOpt {
	return func(r *http.Request) {
		r.Body = io.NopCloser(strings.NewReader(body))
		r.ContentLength = int64(len(body))
	}
}

func headers(kv ...string) reqOpt {
	return func(r *http.Request) {
		for i := 0; i < len(kv); i += 2 {
			r.Header.Add(kv[i], kv[i+1])
		}
	}
}

// fromApp are the headers of a request the application's own page sends
// with fetch(): same origin, the custom header, a JSON body.
func fromApp(r *http.Request) {
	r.Header.Set("Origin", "https://"+strings.ToLower(r.Host))
	r.Header.Set("Sec-Fetch-Site", "same-origin")
	r.Header.Set(RequestHeader, "1")
	r.Header.Set("Content-Type", "application/json")
}

func without(names ...string) reqOpt {
	return func(r *http.Request) {
		for _, n := range names {
			r.Header.Del(n)
		}
	}
}

// errorCode checks that a response is an API error and returns its code and
// the whole "error" object.
func errorCode(t *testing.T, resp *http.Response) (string, map[string]any) {
	t.Helper()
	text := body(t, resp)
	if ct := resp.Header.Get("Content-Type"); ct != "application/json" {
		t.Errorf("status %d: Content-Type %q, want application/json (body %.80q)", resp.StatusCode, ct, text)
	}
	if cc := resp.Header.Get("Cache-Control"); cc != "no-store" {
		t.Errorf("status %d: Cache-Control %q, want no-store", resp.StatusCode, cc)
	}
	var doc struct {
		Error map[string]any `json:"error"`
	}
	if err := json.Unmarshal([]byte(text), &doc); err != nil || doc.Error == nil {
		t.Errorf("status %d: body %.120q is not an API error", resp.StatusCode, text)
		return "", nil
	}
	code, _ := doc.Error["code"].(string)
	for _, c := range code {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
			t.Errorf("error code %q is not lower-case words joined by hyphens", code)
		}
	}
	return code, doc.Error
}

// --- JSON in, JSON out ---------------------------------------------------------

func TestWriteJSONAndWriteError(t *testing.T) {
	rec := httptest.NewRecorder()
	WriteJSON(rec, http.StatusCreated, map[string]any{"id": "I12", "name": "Szűcs Ilona <b>"})
	resp := rec.Result()
	if resp.StatusCode != http.StatusCreated || resp.Header.Get("Content-Type") != "application/json" || resp.Header.Get("Cache-Control") != "no-store" {
		t.Errorf("WriteJSON: %d %v", resp.StatusCode, resp.Header)
	}
	var got map[string]string
	if err := json.Unmarshal([]byte(body(t, resp)), &got); err != nil || got["name"] != "Szűcs Ilona <b>" {
		t.Errorf("WriteJSON body: %v %v", got, err)
	}

	rec = httptest.NewRecorder()
	WriteJSON(rec, http.StatusOK, map[string]any{"f": func() {}})
	if resp := rec.Result(); resp.StatusCode != http.StatusInternalServerError {
		t.Errorf("a value that cannot be encoded: status %d, want 500", resp.StatusCode)
	} else if code, _ := errorCode(t, resp); code != CodeInternal {
		t.Errorf("a value that cannot be encoded: code %q", code)
	}

	cases := []struct {
		name   string
		err    error
		status int
		body   string
		retry  string
	}{
		{"code only", NewError(http.StatusNotFound, CodeNotFound), 404, `{"error":{"code":"not-found"}}`, ""},
		{"with a field", NewError(http.StatusConflict, CodeStaleRevision, "rev", 42), 409, `{"error":{"code":"stale-revision","rev":42}}`, ""},
		{"a field cannot replace the code", NewError(http.StatusBadRequest, "bad-date", "code", "x", "field", "birth"), 400,
			`{"error":{"code":"bad-date","field":"birth"}}`, ""},
		{"rate limit", RateLimited(1500 * time.Millisecond), 429, `{"error":{"code":"rate-limited","retryAfter":2}}`, "2"},
		{"rate limit of no time at all", RateLimited(0), 429, `{"error":{"code":"rate-limited","retryAfter":1}}`, "1"},
		{"wrapped", fmt.Errorf("handler: %w", NewError(http.StatusForbidden, CodeStepUpRequired)), 403, `{"error":{"code":"step-up-required"}}`, ""},
		// Anything else is a bug: nothing of it reaches the client.
		{"any other error", errors.New("open /data/state/accounts.json: permission denied (Kovács)"), 500, `{"error":{"code":"internal"}}`, ""},
		{"nil", nil, 500, `{"error":{"code":"internal"}}`, ""},
		{"an Error without a status", &Error{Code: "x"}, 500, `{"error":{"code":"internal"}}`, ""},
	}
	for _, c := range cases {
		rec := httptest.NewRecorder()
		rec.Header().Set("ETag", `"stale"`)
		WriteError(rec, c.err)
		resp := rec.Result()
		text := strings.TrimSpace(body(t, resp))
		if resp.StatusCode != c.status || text != c.body {
			t.Errorf("%s: %d %s, want %d %s", c.name, resp.StatusCode, text, c.status, c.body)
		}
		if got := resp.Header.Get("Retry-After"); got != c.retry {
			t.Errorf("%s: Retry-After %q, want %q", c.name, got, c.retry)
		}
		if resp.Header.Get("Content-Type") != "application/json" || resp.Header.Get("Cache-Control") != "no-store" || resp.Header.Get("ETag") != "" {
			t.Errorf("%s: headers %v", c.name, resp.Header)
		}
	}

	for name, f := range map[string]func(){
		"odd number of fields": func() { NewError(400, "x", "rev") },
		"field name not text":  func() { NewError(400, "x", 1, 2) },
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("NewError with %s: want a panic", name)
				}
			}()
			f()
		}()
	}
}

type personInput struct {
	Given   string `json:"given"`
	Surname string `json:"surname"`
	Year    int    `json:"year"`
	Note    *struct {
		Text string `json:"text"`
	} `json:"note"`
}

func TestReadJSONIsStrict(t *testing.T) {
	pad := func(total int) string {
		const frame = `{"given":""}`
		return `{"given":"` + strings.Repeat("a", total-len(frame)) + `"}`
	}
	cases := []struct {
		name   string
		body   string
		status int
		code   string
	}{
		{"an object", `{"given":"Ilona","surname":"Szűcs","year":1946}`, 200, ""},
		{"white space around it", " \r\n\t{\"given\":\"Ilona\"}\n\n ", 200, ""},
		{"nested object", `{"note":{"text":"első sor\nmásodik"}}`, 200, ""},
		{"empty object", `{}`, 200, ""},
		{"a surrogate pair written as escapes", `{"given":"\ud83d\ude00"}`, 200, ""},
		{"a field name written with an escape", `{"\u0067iven":"Ilona"}`, 200, ""},
		{"the same name in two objects", `{"given":"Ilona","note":{"text":"x"}}`, 200, ""},
		{"a backslash followed by u and digits", `{"given":"C:\\ud83d"}`, 200, ""},
		{"the replacement character itself", `{"given":"` + "\uFFFD" + `"}`, 200, ""},
		{"exactly the size limit", pad(MaxJSONBody), 200, ""},

		{"one byte over the size limit", pad(MaxJSONBody + 1), 413, CodeBodyTooLarge},
		{"far over the size limit", pad(4 * MaxJSONBody), 413, CodeBodyTooLarge},

		{"empty body", "", 400, CodeInvalidJSON},
		{"only white space", " \n ", 400, CodeInvalidJSON},
		{"unknown field", `{"given":"Ilona","admin":true}`, 400, CodeInvalidJSON},
		{"unknown field in a nested object", `{"note":{"text":"x","html":"<b>"}}`, 400, CodeInvalidJSON},
		// encoding/json alone takes a field in any letter case and, of a
		// name that is there twice, the last: two readers of one body
		// could then see two requests.
		{"a field name in other letters", `{"Given":"Ilona"}`, 400, CodeInvalidJSON},
		{"a field name in capitals", `{"YEAR":1946}`, 400, CodeInvalidJSON},
		{"a nested field name in other letters", `{"note":{"Text":"x"}}`, 400, CodeInvalidJSON},
		{"a field twice", `{"given":"Ilona","given":"Mária"}`, 400, CodeInvalidJSON},
		{"a field twice with the same value", `{"year":1946,"surname":"Szűcs","year":1946}`, 400, CodeInvalidJSON},
		{"a field twice, once in other letters", `{"given":"Ilona","GIVEN":"Mária"}`, 400, CodeInvalidJSON},
		{"a field twice in a nested object", `{"note":{"text":"a","text":"b"}}`, 400, CodeInvalidJSON},
		{"a field twice, once written with an escape", `{"given":"Ilona","\u0067iven":"Mária"}`, 400, CodeInvalidJSON},
		{"wrong type", `{"year":"1946"}`, 400, CodeInvalidJSON},
		{"cut off", `{"given":"Ilo`, 400, CodeInvalidJSON},
		{"two values", `{"given":"Ilona"} {"given":"Mária"}`, 400, CodeInvalidJSON},
		{"text after the value", `{"given":"Ilona"}x`, 400, CodeInvalidJSON},
		{"a comma after the value", `{"given":"Ilona"},`, 400, CodeInvalidJSON},
		{"an array", `[{"given":"Ilona"}]`, 400, CodeInvalidJSON},
		{"a string", `"Ilona"`, 400, CodeInvalidJSON},
		{"a number", `1946`, 400, CodeInvalidJSON},
		{"null", `null`, 400, CodeInvalidJSON},
		{"byte order mark", "\ufeff" + `{"given":"Ilona"}`, 400, CodeInvalidJSON},
		{"a form", `given=Ilona&surname=Sz%C5%B1cs`, 400, CodeInvalidJSON},

		{"invalid UTF-8 in a value", "{\"given\":\"Ilon\xe1\"}", 400, CodeInvalidUTF8},
		{"invalid UTF-8 in a field name", "{\"giv\xffen\":\"x\"}", 400, CodeInvalidUTF8},
		{"a cut-off UTF-8 sequence", "{\"given\":\"Sz\xc5\"}", 400, CodeInvalidUTF8},
		{"a high surrogate alone", `{"given":"\ud83d"}`, 400, CodeInvalidUTF8},
		{"a low surrogate alone", `{"given":"\ude00"}`, 400, CodeInvalidUTF8},
		{"a high surrogate followed by a letter", `{"given":"\ud83dA"}`, 400, CodeInvalidUTF8},
		{"a high surrogate followed by another escape", `{"given":"\ud83d\u0041"}`, 400, CodeInvalidUTF8},
		{"two high surrogates", `{"given":"\ud83d\ud83d\ude00"}`, 400, CodeInvalidUTF8},
		{"a lone surrogate in upper case", `{"given":"\uD83D"}`, 400, CodeInvalidUTF8},
	}
	for _, c := range cases {
		for _, chunked := range []bool{false, true} {
			req := httptest.NewRequest(http.MethodPost, "/api/people", strings.NewReader(c.body))
			if chunked {
				req.ContentLength = -1 // the length is not announced
			}
			rec := httptest.NewRecorder()
			var in personInput
			err := ReadJSON(rec, req, &in)
			if c.status == 200 {
				if err != nil {
					t.Errorf("%s (chunked=%v): %v, want it read", c.name, chunked, err)
				}
				continue
			}
			var e *Error
			if !errors.As(err, &e) || e.Status != c.status || e.Code != c.code {
				t.Errorf("%s (chunked=%v): %v, want %d %s", c.name, chunked, err, c.status, c.code)
			}
		}
	}

	// What was read is what was sent: nothing is replaced on the way.
	var in personInput
	req := httptest.NewRequest(http.MethodPost, "/api/people", strings.NewReader(`{"given":"Ilona \ud83d\ude00","surname":"Szűcs"}`))
	if err := ReadJSON(httptest.NewRecorder(), req, &in); err != nil || in.Given != "Ilona 😀" || in.Surname != "Szűcs" {
		t.Errorf("read %+v, %v", in, err)
	}
	if !utf8.ValidString(in.Given) || strings.ContainsRune(in.Given, utf8.RuneError) {
		t.Errorf("a replacement character got in: %q", in.Given)
	}

	// A body announced as too large is refused before a byte of it is read.
	big := &countingReader{r: strings.NewReader(pad(2 * MaxJSONBody))}
	req = httptest.NewRequest(http.MethodPost, "/api/people", big)
	req.ContentLength = 2 * MaxJSONBody
	var e *Error
	if err := ReadJSON(httptest.NewRecorder(), req, &in); !errors.As(err, &e) || e.Status != http.StatusRequestEntityTooLarge || big.n != 0 {
		t.Errorf("announced as too large: %v after reading %d bytes", err, big.n)
	}
	// Without the announcement no more is read than the limit and a little.
	big = &countingReader{r: strings.NewReader(pad(8 * MaxJSONBody))}
	req = httptest.NewRequest(http.MethodPost, "/api/people", big)
	req.ContentLength = -1
	if err := ReadJSON(httptest.NewRecorder(), req, &in); !errors.As(err, &e) || e.Status != http.StatusRequestEntityTooLarge || big.n > MaxJSONBody+64<<10 {
		t.Errorf("too large, not announced: %v after reading %d bytes", err, big.n)
	}

	// A body that breaks off is the client's problem, not a 500.
	req = httptest.NewRequest(http.MethodPost, "/api/people", io.MultiReader(strings.NewReader(`{"given":"Il`), failingReader{}))
	req.ContentLength = -1
	if err := ReadJSON(httptest.NewRecorder(), req, &in); !errors.As(err, &e) || e.Status != http.StatusBadRequest || e.Code != CodeBodyIncomplete {
		t.Errorf("broken connection: %v", err)
	}
}

type countingReader struct {
	r io.Reader
	n int
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += n
	return n, err
}

type failingReader struct{}

func (failingReader) Read([]byte) (int, error) { return 0, errors.New("connection reset") }

// --- everything under /api is JSON ----------------------------------------------

func TestEveryAnswerUnderAPIIsJSON(t *testing.T) {
	srv, _ := newAPIServer(t, func(s *Server, mux *http.ServeMux) {
		s.handle(mux, "GET /api/tree", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			WriteJSON(w, http.StatusOK, map[string]any{"rev": 1})
		}))
		s.handle(mux, "POST /api/people", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			WriteJSON(w, http.StatusOK, map[string]any{"ok": true})
		}))
		s.handle(mux, "GET /api/boom", http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic("x") }))
	})
	h := srv.Handler()
	cases := []struct {
		method, target string
		status         int
		code           string
		opts           []reqOpt
	}{
		{"GET", "/api/tree", 200, "", nil},
		{"HEAD", "/api/tree", 200, "", nil},
		// No route, or not this method: the same JSON 404.
		{"GET", "/api/nothing", 404, CodeNotFound, nil},
		{"GET", "/api/people", 404, CodeNotFound, nil},
		{"POST", "/api/tree", 404, CodeNotFound, []reqOpt{fromApp}},
		{"DELETE", "/api/tree/I1", 404, CodeNotFound, []reqOpt{fromApp}},
		// Spellings the router would answer with a redirect, or that mean
		// different things to nginx and to the router.
		{"GET", "/api", 404, CodeNotFound, nil},
		{"GET", "/api/", 404, CodeNotFound, nil},
		{"GET", "/api/tree/", 404, CodeNotFound, nil},
		{"GET", "/api//tree", 404, CodeNotFound, nil},
		{"GET", "/api/./tree", 404, CodeNotFound, nil},
		{"GET", "/api/x/../tree", 404, CodeNotFound, nil},
		{"GET", "/api/../api/tree", 404, CodeNotFound, nil},
		{"GET", "/api/tr%65e", 404, CodeNotFound, nil},
		{"GET", "/%61pi/tree", 404, CodeNotFound, nil},
		{"GET", "/api%2ftree", 404, CodeNotFound, nil},
		{"GET", "/API/tree", 404, CodeNotFound, nil},
		{"GET", "/Api/Tree", 404, CodeNotFound, nil},
		{"POST", "/API/people", 404, CodeNotFound, []reqOpt{fromApp}},
		{"POST", "/api//people", 404, CodeNotFound, []reqOpt{fromApp}},
		{"GET", "/api/tree%00", 404, CodeNotFound, nil},
		// Not under /api as they are spelt, but under it once cleaned:
		// the router would answer these with a redirect to the clean path.
		{"GET", "//api/tree", 404, CodeNotFound, nil},
		{"GET", "/./api/tree", 404, CodeNotFound, nil},
		{"GET", "/x/../api/tree", 404, CodeNotFound, nil},
		{"GET", "//API/tree", 404, CodeNotFound, nil},
		{"GET", "///api", 404, CodeNotFound, nil},
		{"HEAD", "//api/tree", 404, "", nil},
		{"POST", "//api/people", 404, CodeNotFound, []reqOpt{fromApp}},
		{"POST", "/x/../api/people", 404, CodeNotFound, []reqOpt{fromApp}},
		{"DELETE", "/./api/tree", 404, CodeNotFound, []reqOpt{fromApp}},
		{"GET", `/api/tree%5c`, 404, CodeNotFound, nil},
		// Refusals of the middleware.
		{"POST", "/api/people", 403, CodeRequestHeader, []reqOpt{fromApp, without(RequestHeader)}},
		{"POST", "/api/people", 403, CodeCrossOrigin, []reqOpt{fromApp, without("Sec-Fetch-Site"), headers("Sec-Fetch-Site", "same-site")}},
		{"POST", "/api/people", 415, CodeUnsupportedMediaType, []reqOpt{fromApp, without("Content-Type")}},
		{"OPTIONS", "/api/people", 403, CodeRequestHeader, nil},
		{"GET", "/api/boom", 500, CodeInternal, nil},
		{"POST", "/api/people", 200, "", []reqOpt{fromApp}},
	}
	for _, c := range cases {
		name := c.method + " " + c.target
		resp := do(t, h, c.method, c.target, c.opts...)
		if resp.StatusCode != c.status {
			t.Errorf("%s: status %d, want %d", name, resp.StatusCode, c.status)
		}
		if resp.StatusCode >= 300 && resp.StatusCode < 400 || resp.Header.Get("Location") != "" {
			t.Errorf("%s: a redirect (%d to %q)", name, resp.StatusCode, resp.Header.Get("Location"))
		}
		checkSecurityHeaders(t, resp)
		if c.code == "" {
			if ct := resp.Header.Get("Content-Type"); ct != "application/json" {
				t.Errorf("%s: Content-Type %q", name, ct)
			}
			continue
		}
		if code, _ := errorCode(t, resp); code != c.code {
			t.Errorf("%s: code %q, want %q", name, code, c.code)
		}
	}

	// A request that did not come through nginx learns nothing, not even
	// that /api is special: the same bare answers as for any other path.
	for _, target := range []string{"/api/tree", "/api/nothing", "/API/x"} {
		if resp := do(t, h, "GET", target, noSecret); resp.StatusCode != 403 || body(t, resp) != "forbidden\n" {
			t.Errorf("GET %s without the proxy secret: %d", target, resp.StatusCode)
		}
		if resp := do(t, h, "GET", target, host("evil.example.org")); resp.StatusCode != 421 || body(t, resp) != "misdirected request\n" {
			t.Errorf("GET %s for another host: %d", target, resp.StatusCode)
		}
	}
}

func TestHandleRefusesRoutesOutsideTheAPI(t *testing.T) {
	srv, _ := newTestServer(t)
	nop := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})
	for _, pattern := range []string{"/api/tree", "GET /tree", "GET /api", "GET /api/", "GET /api/tree/", "GET /apix/tree", " /api/tree"} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("handle(%q): want a panic", pattern)
				}
			}()
			srv.handle(http.NewServeMux(), pattern, nop)
		}()
	}
	func() {
		defer func() {
			if recover() == nil {
				t.Error("Limits without Total and Idle: want a panic")
			}
		}()
		withLimits(Limits{}, nop)
	}()
}

// --- cross-origin and CSRF -----------------------------------------------------

func TestCrossOriginRequestsAreRejected(t *testing.T) {
	var ran atomic.Int64
	ok := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ran.Add(1)
		WriteJSON(w, http.StatusOK, map[string]any{"ok": true})
	})
	srv, _ := newAPIServer(t, func(s *Server, mux *http.ServeMux) {
		s.handle(mux, "GET /api/tree", ok)
		s.handle(mux, "POST /api/people", ok)
		s.handle(mux, "DELETE /api/people/{id}", ok)
		s.handle(mux, "PUT /api/people/{id}/photo", ok, accepts("image/jpeg", "image/png"))
	})
	h := srv.Handler()
	const cookie = "__Host-ft_session=0123456789abcdef"
	type tc struct {
		name   string
		method string
		target string
		opts   []reqOpt
		status int
		code   string
	}
	post := func(name string, status int, code string, opts ...reqOpt) tc {
		return tc{name, "POST", "/api/people", append([]reqOpt{headers("Cookie", cookie), withBody(`{}`)}, opts...), status, code}
	}
	cases := []tc{
		// What the application itself sends.
		post("the app's own fetch", 200, "", fromApp),
		post("the app on the second host name", 200, "", host("family.example.org"), fromApp),
		post("a client that is not a browser (no Origin, no Sec-Fetch-Site)", 200, "", fromApp, without("Origin", "Sec-Fetch-Site")),
		post("a browser that sends Origin but not Sec-Fetch-Site", 200, "", fromApp, without("Sec-Fetch-Site")),
		{"delete from the app", "DELETE", "/api/people/I12", []reqOpt{fromApp}, 200, ""},

		// The three classic ones: a sibling site under the same registrable
		// domain, the same name over plain http, and a request without the
		// custom header.
		post("from https://evil.example.org (same-site for the browser)", 403, CodeCrossOrigin,
			fromApp, without("Sec-Fetch-Site", "Origin"), headers("Origin", "https://evil.example.org", "Sec-Fetch-Site", "same-site")),
		post("from https://evil.example.org, old browser without Sec-Fetch-Site", 403, CodeCrossOrigin,
			fromApp, without("Sec-Fetch-Site", "Origin"), headers("Origin", "https://evil.example.org")),
		post("from http://csaladfa.example.org", 403, CodeCrossOrigin,
			fromApp, without("Sec-Fetch-Site", "Origin"), headers("Origin", "http://csaladfa.example.org", "Sec-Fetch-Site", "cross-site")),
		// (CrossOriginProtection alone compares only the host of Origin
		// with Host and would let this one through.)
		post("from http://csaladfa.example.org, old browser without Sec-Fetch-Site", 403, CodeCrossOrigin,
			fromApp, without("Sec-Fetch-Site", "Origin"), headers("Origin", "http://csaladfa.example.org")),
		post("without the custom header", 403, CodeRequestHeader, fromApp, without(RequestHeader)),

		// Variations.
		post("custom header with another value", 403, CodeRequestHeader, fromApp, without(RequestHeader), headers(RequestHeader, "true")),
		post("custom header empty", 403, CodeRequestHeader, fromApp, without(RequestHeader), headers(RequestHeader, "")),
		post("custom header sent twice", 403, CodeRequestHeader, fromApp, headers(RequestHeader, "1")),
		post("from another site altogether", 403, CodeCrossOrigin,
			fromApp, without("Sec-Fetch-Site", "Origin"), headers("Origin", "https://other.example.net", "Sec-Fetch-Site", "cross-site")),
		post("Origin: null (a sandboxed frame)", 403, CodeCrossOrigin, fromApp, without("Sec-Fetch-Site", "Origin"), headers("Origin", "null")),
		post("Origin with a port", 403, CodeCrossOrigin, fromApp, without("Sec-Fetch-Site", "Origin"), headers("Origin", "https://csaladfa.example.org:8443")),
		post("Origin with a trailing dot", 403, CodeCrossOrigin, fromApp, without("Sec-Fetch-Site", "Origin"), headers("Origin", "https://csaladfa.example.org.")),
		post("Origin with a path", 403, CodeCrossOrigin, fromApp, without("Sec-Fetch-Site", "Origin"), headers("Origin", "https://csaladfa.example.org/")),
		post("Origin of the other host name", 403, CodeCrossOrigin, fromApp, without("Sec-Fetch-Site", "Origin"), headers("Origin", "https://family.example.org")),
		post("the other host name claiming same-origin", 403, CodeCrossOrigin, fromApp, without("Origin"), headers("Origin", "https://family.example.org")),
		post("two Origin headers", 403, CodeCrossOrigin, fromApp, headers("Origin", "https://evil.example.org")),
		post("two Sec-Fetch-Site headers", 403, CodeCrossOrigin, fromApp, headers("Sec-Fetch-Site", "same-site")),
		post("an unknown Sec-Fetch-Site value", 403, CodeCrossOrigin, fromApp, without("Sec-Fetch-Site"), headers("Sec-Fetch-Site", "SAME-ORIGIN")),

		// What a form or a script on another page can send without the
		// browser asking first: three content types, no custom header.
		post("a cross-site form, urlencoded", 403, CodeCrossOrigin,
			headers("Origin", "https://evil.example.org", "Sec-Fetch-Site", "same-site", "Content-Type", "application/x-www-form-urlencoded")),
		post("a cross-site form, multipart", 403, CodeCrossOrigin,
			headers("Origin", "https://evil.example.org", "Sec-Fetch-Site", "same-site", "Content-Type", "multipart/form-data; boundary=x")),
		post("a cross-site form, text/plain carrying JSON", 403, CodeCrossOrigin,
			headers("Origin", "https://evil.example.org", "Sec-Fetch-Site", "same-site", "Content-Type", "text/plain")),
		post("a form without any telling header", 403, CodeRequestHeader, headers("Content-Type", "text/plain")),

		// The content type is exact.
		post("no Content-Type", 415, CodeUnsupportedMediaType, fromApp, without("Content-Type")),
		post("text/plain", 415, CodeUnsupportedMediaType, fromApp, without("Content-Type"), headers("Content-Type", "text/plain")),
		post("JSON with a charset parameter", 415, CodeUnsupportedMediaType, fromApp, without("Content-Type"), headers("Content-Type", "application/json; charset=utf-8")),
		post("JSON in another letter case", 415, CodeUnsupportedMediaType, fromApp, without("Content-Type"), headers("Content-Type", "Application/JSON")),
		post("two Content-Type headers", 415, CodeUnsupportedMediaType, fromApp, headers("Content-Type", "application/json")),
		post("a photo's type on a JSON route", 415, CodeUnsupportedMediaType, fromApp, without("Content-Type"), headers("Content-Type", "image/jpeg")),
		{"delete without Content-Type", "DELETE", "/api/people/I12", []reqOpt{fromApp, without("Content-Type")}, 415, CodeUnsupportedMediaType},
		{"delete without the custom header", "DELETE", "/api/people/I12", []reqOpt{fromApp, without(RequestHeader)}, 403, CodeRequestHeader},

		// A route that takes raw bytes names its own types, and only those.
		{"upload, jpeg", "PUT", "/api/people/I12/photo", []reqOpt{fromApp, without("Content-Type"), headers("Content-Type", "image/jpeg")}, 200, ""},
		{"upload, png", "PUT", "/api/people/I12/photo", []reqOpt{fromApp, without("Content-Type"), headers("Content-Type", "image/png")}, 200, ""},
		{"upload, JSON", "PUT", "/api/people/I12/photo", []reqOpt{fromApp}, 415, CodeUnsupportedMediaType},
		{"upload, svg", "PUT", "/api/people/I12/photo", []reqOpt{fromApp, without("Content-Type"), headers("Content-Type", "image/svg+xml")}, 415, CodeUnsupportedMediaType},
		{"upload without the custom header", "PUT", "/api/people/I12/photo", []reqOpt{fromApp, without(RequestHeader, "Content-Type"), headers("Content-Type", "image/jpeg")}, 403, CodeRequestHeader},
		{"upload from a sibling site", "PUT", "/api/people/I12/photo",
			[]reqOpt{headers("Origin", "https://evil.example.org", "Sec-Fetch-Site", "same-site", RequestHeader, "1", "Content-Type", "image/jpeg")}, 403, CodeCrossOrigin},

		// Reading: the app's own pages only, when the browser says where
		// the request comes from.
		{"read from the app", "GET", "/api/tree", []reqOpt{headers("Sec-Fetch-Site", "same-origin", "Cookie", cookie)}, 200, ""},
		{"read typed into the address bar", "GET", "/api/tree", []reqOpt{headers("Sec-Fetch-Site", "none")}, 200, ""},
		{"read by a client that is not a browser", "GET", "/api/tree", nil, 200, ""},
		{"read from a sibling site", "GET", "/api/tree", []reqOpt{headers("Sec-Fetch-Site", "same-site", "Cookie", cookie)}, 403, CodeCrossOrigin},
		{"read from another site", "GET", "/api/tree", []reqOpt{headers("Sec-Fetch-Site", "cross-site", "Cookie", cookie)}, 403, CodeCrossOrigin},
		{"HEAD from a sibling site", "HEAD", "/api/tree", []reqOpt{headers("Sec-Fetch-Site", "same-site")}, 403, CodeCrossOrigin},

		// A route that does not exist is not a way to find out more.
		{"unknown route from a sibling site", "POST", "/api/nothing", []reqOpt{headers("Origin", "https://evil.example.org", "Sec-Fetch-Site", "same-site")}, 403, CodeCrossOrigin},
		{"unknown route from the app", "POST", "/api/nothing", []reqOpt{fromApp}, 404, CodeNotFound},
	}
	for _, c := range cases {
		before := ran.Load()
		resp := do(t, h, c.method, c.target, c.opts...)
		if resp.StatusCode != c.status {
			t.Errorf("%s: status %d, want %d", c.name, resp.StatusCode, c.status)
		}
		checkSecurityHeaders(t, resp)
		if resp.Header.Get("Access-Control-Allow-Origin") != "" || resp.Header.Get("Access-Control-Allow-Credentials") != "" {
			t.Errorf("%s: the answer permits cross-origin reading: %v", c.name, resp.Header)
		}
		handled := ran.Load() != before
		if c.status == 200 {
			if !handled {
				t.Errorf("%s: the handler did not run", c.name)
			}
			continue
		}
		if handled {
			t.Errorf("%s: the handler ran although the request was refused", c.name)
		}
		if c.method == "HEAD" {
			continue
		}
		if code, _ := errorCode(t, resp); code != c.code {
			t.Errorf("%s: code %q, want %q", c.name, code, c.code)
		}
	}

	// Outside the API the same rule holds for anything that is not a read:
	// a page of another site cannot post to this one. Reads are not
	// restricted there: links to the site from anywhere must open it.
	for _, site := range []string{"same-site", "cross-site"} {
		resp := do(t, h, "POST", "/", headers("Sec-Fetch-Site", site, "Origin", "https://evil.example.org"))
		if text := body(t, resp); resp.StatusCode != 403 || text != "forbidden\n" {
			t.Errorf("POST / from %s: %d %q", site, resp.StatusCode, text)
		}
		resp = do(t, h, "GET", "/person/I12", headers("Sec-Fetch-Site", site))
		if resp.StatusCode != 200 {
			t.Errorf("GET /person/I12 from %s (a link in the family chat): %d, want 200", site, resp.StatusCode)
		}
	}
	// A preflight is never answered with a permission.
	resp := do(t, h, "OPTIONS", "/api/people", headers("Origin", "https://evil.example.org", "Sec-Fetch-Site", "same-site",
		"Access-Control-Request-Method", "POST", "Access-Control-Request-Headers", "x-ft-request,content-type"))
	if resp.StatusCode < 400 || resp.Header.Get("Access-Control-Allow-Origin") != "" || resp.Header.Get("Access-Control-Allow-Headers") != "" {
		t.Errorf("preflight: %d %v", resp.StatusCode, resp.Header)
	}
}

// --- client address ------------------------------------------------------------

func TestClientIPComesFromXRealIP(t *testing.T) {
	var got struct {
		addr netip.Addr
		ok   bool
		ran  bool
	}
	srv, _ := newAPIServer(t, func(s *Server, mux *http.ServeMux) {
		s.handle(mux, "GET /api/whoami", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			got.addr, got.ok = ClientIP(r.Context())
			got.ran = true
			WriteJSON(w, http.StatusOK, map[string]any{})
		}))
	})
	h := srv.Handler()
	cases := []struct {
		name string
		opts []reqOpt
		want string // "" = unknown
	}{
		{"IPv4", []reqOpt{headers(RealIPHeader, "203.0.113.7")}, "203.0.113.7"},
		{"IPv6", []reqOpt{headers(RealIPHeader, "2001:db8::7")}, "2001:db8::7"},
		{"IPv6 spelt out", []reqOpt{headers(RealIPHeader, "2001:0db8:0000:0000:0000:0000:0000:0007")}, "2001:db8::7"},
		{"IPv4 written as IPv6", []reqOpt{headers(RealIPHeader, "::ffff:203.0.113.7")}, "203.0.113.7"},
		{"with a zone", []reqOpt{headers(RealIPHeader, "fe80::1%eth0")}, "fe80::1"},
		{"missing", nil, ""},
		{"empty", []reqOpt{headers(RealIPHeader, "")}, ""},
		{"not an address", []reqOpt{headers(RealIPHeader, "unknown")}, ""},
		{"address and port", []reqOpt{headers(RealIPHeader, "203.0.113.7:4711")}, ""},
		{"a list", []reqOpt{headers(RealIPHeader, "203.0.113.7, 10.0.0.1")}, ""},
		{"sent twice", []reqOpt{headers(RealIPHeader, "203.0.113.7", RealIPHeader, "198.51.100.1")}, ""},
		// Only nginx's header counts; what a client can set means nothing.
		{"X-Forwarded-For only", []reqOpt{headers("X-Forwarded-For", "198.51.100.1", "Forwarded", "for=198.51.100.1")}, ""},
		{"X-Forwarded-For beside it", []reqOpt{headers(RealIPHeader, "203.0.113.7", "X-Forwarded-For", "198.51.100.1")}, "203.0.113.7"},
	}
	for _, c := range cases {
		got.ran = false
		if resp := do(t, h, "GET", "/api/whoami", c.opts...); resp.StatusCode != 200 || !got.ran {
			t.Fatalf("%s: status %d", c.name, resp.StatusCode)
		}
		if c.want == "" {
			if got.ok || got.addr.IsValid() {
				t.Errorf("%s: client address %v, want unknown", c.name, got.addr)
			}
			continue
		}
		if !got.ok || got.addr != netip.MustParseAddr(c.want) {
			t.Errorf("%s: client address %v (known=%v), want %s", c.name, got.addr, got.ok, c.want)
		}
	}
	// Without nginx's secret the header is not even looked at.
	got.ran = false
	if resp := do(t, h, "GET", "/api/whoami", noSecret, headers(RealIPHeader, "203.0.113.7")); resp.StatusCode != 403 || got.ran {
		t.Errorf("without the proxy secret: status %d, handler ran: %v", resp.StatusCode, got.ran)
	}
	// Outside a request, and for handler tests.
	if _, ok := ClientIP(context.Background()); ok {
		t.Error("a bare context has a client address")
	}
	ctx := WithClientIP(context.Background(), netip.MustParseAddr("::ffff:192.0.2.1"))
	if addr, ok := ClientIP(ctx); !ok || addr != netip.MustParseAddr("192.0.2.1") {
		t.Errorf("WithClientIP: %v %v", addr, ok)
	}
}

// --- panics ----------------------------------------------------------------------

func TestPanicUnderAPIAnswersJSON(t *testing.T) {
	srv, logs := newAPIServer(t, func(s *Server, mux *http.ServeMux) {
		s.handle(mux, "GET /api/people/{id}", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var m map[string]int
			m[r.PathValue("id")] = 1 // a bug
		}))
		s.handle(mux, "GET /api/half/{id}", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"persons":[{"id":"I1"},`)
			panic("boom in the middle")
		}))
	})
	resp := do(t, srv.Handler(), "GET", "/api/people/Kovacs-Janos")
	if resp.StatusCode != http.StatusInternalServerError {
		t.Errorf("status %d, want 500", resp.StatusCode)
	}
	if code, obj := errorCode(t, resp); code != CodeInternal || len(obj) != 1 {
		t.Errorf("error object %v", obj)
	}
	checkSecurityHeaders(t, resp)
	text := logs.String()
	if !strings.Contains(text, "handler panic") || !strings.Contains(text, "assignment to entry in nil map") {
		t.Errorf("the panic is not in the log:\n%s", text)
	}
	if !strings.Contains(text, `route="GET /api/people/{id}"`) {
		t.Errorf("the route pattern is not in the log:\n%s", text)
	}
	if !strings.Contains(text, "api_test.go") {
		t.Errorf("no stack in the log:\n%s", text)
	}
	if strings.Contains(text, "Kovacs") {
		t.Errorf("the request path is in the log:\n%s", text)
	}

	// When half of an answer is out already, the connection is cut: the
	// client must not take the half for the whole.
	addr, _, _ := startServer(t, srv, time.Second)
	_, raw := rawRequest(t, addr, "GET /api/half/I1 HTTP/1.1\r\nHost: "+testHost+"\r\n"+ProxySecretHeader+": "+testSecret+"\r\n\r\n")
	if strings.Contains(raw, "internal") || strings.HasSuffix(raw, "0\r\n\r\n") {
		t.Errorf("a panic after the response had started: the response was finished as if nothing happened:\n%q", raw)
	}
	if !strings.Contains(logs.String(), "boom in the middle") || !strings.Contains(logs.String(), "responseStarted=true") {
		t.Errorf("the second panic is not in the log:\n%s", logs)
	}
	// The server is still there.
	if status, _ := rawRequest(t, addr, "GET /healthz HTTP/1.1\r\nHost: "+testHost+"\r\n"+ProxySecretHeader+": "+testSecret+"\r\nConnection: close\r\n\r\n"); !strings.Contains(status, " 200 ") {
		t.Errorf("after the panics: %q", status)
	}
}
