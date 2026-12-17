package httpd

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"path"
	"strconv"
	"strings"
	"time"
)

// What the API sends back (the contract is docs/API.md): JSON only, never
// cached, and for an error nothing but a code the frontend translates:
//
//	{"error":{"code":"stale-revision","rev":42}}
//
// The server sends no prose a user would read. Fields beside the code are
// optional and never sensitive (a revision, a number of seconds).

// Error codes the groundwork itself answers with. The codes of the business
// routes are defined where those routes are; all are lower-case words joined
// by hyphens.
const (
	// 400: the body is not one JSON object of the expected shape.
	CodeInvalidJSON = "invalid-json"
	// 400: the body is not valid UTF-8.
	CodeInvalidUTF8 = "invalid-utf8"
	// 401: no session (set by the session layer).
	CodeNotSignedIn = "not-signed-in"
	// 403: the request did not come from a page of this site.
	CodeCrossOrigin = "cross-origin"
	// 403: an API request that changes something lacks "X-FT-Request: 1".
	CodeRequestHeader = "request-header-missing"
	// 403: an admin action needs the admin password first.
	CodeStepUpRequired = "step-up-required"
	// 404: no such route or thing.
	CodeNotFound = "not-found"
	// 409: the change was made against an older revision; the field "rev"
	// carries the current one.
	CodeStaleRevision = "stale-revision"
	// 413: the body is larger than the route allows.
	CodeBodyTooLarge = "body-too-large"
	// 415: the Content-Type is not exactly what the route takes.
	CodeUnsupportedMediaType = "unsupported-media-type"
	// 429: too many requests; the Retry-After header and the field
	// "retryAfter" say how many seconds to wait.
	CodeRateLimited = "rate-limited"
	// 500: a bug. Details are in the server log only.
	CodeInternal = "internal"
	// 503: the tree is read-only until an administrator has dealt with it.
	CodeNeedsAdmin = "needs-admin"
	// 507: the quota is used up or the disk is below its floor.
	CodeStorageFull = "storage-full"
)

// jsonContentType is what every API response says, and the one Content-Type
// an API request with a JSON body may have.
const jsonContentType = "application/json"

// Error is an API error: a status, a code and optional extra fields.
type Error struct {
	Status int
	Code   string
	// Fields are further members of the "error" object. Nothing sensitive
	// and no text for users: numbers, ids, codes.
	Fields map[string]any
	// RetryAfter, when positive, is sent as the Retry-After header (whole
	// seconds, rounded up) and as the field "retryAfter".
	RetryAfter time.Duration
}

func (e *Error) Error() string { return fmt.Sprintf("httpd: %d %s", e.Status, e.Code) }

// NewError returns an API error. Pairs of key and value may follow:
//
//	NewError(http.StatusConflict, CodeStaleRevision, "rev", current)
func NewError(status int, code string, fields ...any) *Error {
	e := &Error{Status: status, Code: code}
	if len(fields)%2 != 0 {
		panic("httpd: NewError needs pairs of key and value")
	}
	for i := 0; i < len(fields); i += 2 {
		key, ok := fields[i].(string)
		if !ok {
			panic("httpd: NewError field names are strings")
		}
		if e.Fields == nil {
			e.Fields = map[string]any{}
		}
		e.Fields[key] = fields[i+1]
	}
	return e
}

// RateLimited is the 429 answer: try again after wait.
func RateLimited(wait time.Duration) *Error {
	return &Error{Status: http.StatusTooManyRequests, Code: CodeRateLimited, RetryAfter: max(wait, time.Second)}
}

// WriteJSON sends v as the JSON body of a response with the given status.
// A value that cannot be encoded is a bug and becomes a 500.
func WriteJSON(w http.ResponseWriter, status int, v any) {
	body, err := json.Marshal(v)
	if err != nil {
		status, body = http.StatusInternalServerError, errorBody(&Error{Code: CodeInternal})
	}
	h := w.Header()
	h.Set("Content-Type", jsonContentType)
	h.Set("Cache-Control", "no-store")
	h.Del("ETag")
	w.WriteHeader(status)
	_, _ = w.Write(append(body, '\n'))
}

// WriteError sends an error in the API's shape. An *Error (also a wrapped
// one) is sent as it is; any other error is a 500 with the code "internal"
// and nothing of its text. Logging is the caller's business.
func WriteError(w http.ResponseWriter, err error) {
	var e *Error
	if !errors.As(err, &e) || e.Status < 400 || e.Code == "" {
		e = &Error{Status: http.StatusInternalServerError, Code: CodeInternal}
	}
	if e.RetryAfter > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(retrySeconds(e.RetryAfter)))
	}
	h := w.Header()
	h.Set("Content-Type", jsonContentType)
	h.Set("Cache-Control", "no-store")
	h.Del("ETag")
	w.WriteHeader(e.Status)
	_, _ = w.Write(append(errorBody(e), '\n'))
}

func retrySeconds(d time.Duration) int {
	return int((d + time.Second - 1) / time.Second)
}

func errorBody(e *Error) []byte {
	inner := map[string]any{}
	maps.Copy(inner, e.Fields)
	if e.RetryAfter > 0 {
		inner["retryAfter"] = retrySeconds(e.RetryAfter)
	}
	inner["code"] = e.Code
	body, err := json.Marshal(map[string]any{"error": inner})
	if err != nil {
		// A field that cannot be encoded: the code alone still can.
		body, _ = json.Marshal(map[string]any{"error": map[string]any{"code": e.Code}})
	}
	return body
}

// plainError writes a short, detail-free plain-text error. It is what a
// caller gets who is not the application's own frontend talking to the API:
// a request without the proxy secret or for another host, and errors for
// static files.
func plainError(w http.ResponseWriter, code int) {
	h := w.Header()
	h.Set("Content-Type", "text/plain; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Del("ETag")
	w.WriteHeader(code)
	_, _ = w.Write([]byte(strings.ToLower(http.StatusText(code)) + "\n"))
}

// isAPIRequest reports whether the request is for /api or something below
// it, in any spelling and letter case of the decoded path, including a path
// that only gets there when it is cleaned ("//api/x", "/./api/x",
// "/x/../api/x": the router would redirect those to the clean path).
// Everything such a request is answered with, once it is past the
// proxy-secret and host checks, is JSON.
func isAPIRequest(r *http.Request) bool {
	p := r.URL.Path
	return isAPIPath(strings.TrimPrefix(p, "/")) || isAPIPath(strings.TrimPrefix(path.Clean("/"+p), "/"))
}

// fail answers a request that a middleware or the router refuses: JSON under
// /api, plain text elsewhere.
func fail(w http.ResponseWriter, r *http.Request, status int, code string) {
	if isAPIRequest(r) {
		WriteError(w, &Error{Status: status, Code: code})
		return
	}
	plainError(w, status)
}
