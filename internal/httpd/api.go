package httpd

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"familytree/internal/auth"
	"familytree/internal/store"
	"familytree/internal/tree"
)

// The API: every route is one line of the table in api_routes.go, and this
// file is the one place that decides whether a request may reach its
// handler. docs/API.md is the contract the frontend is written against.
//
// A request that has passed the middleware (proxy secret, host, path,
// cross-origin and CSRF checks) goes through Server.enforce:
//
//	1. who       the session cookie -> auth.Identity, or 401
//	2. may they  the route's role, then its step-up; 403
//	3. how often the route's rate limit; 429
//	4. what      the JSON body, strictly, at most 256 kB; 400, 413
//	5. this one  the route's rule about the thing addressed (only its
//	             author may delete this person, ...); 403
//	6. the handler
//
// Handlers do no authorisation of their own. They may ask the identity for
// facts to report (may the caller delete this person?) but never decide
// with them. The services check the rules that can be raced once more
// inside the change itself (see auth.Service).

// SessionCookie is the name of the session cookie. The "__Host-" prefix
// makes browsers refuse it unless it is Secure, has Path=/ and no Domain,
// so no sibling site under the same registrable domain can set or
// overwrite it.
const SessionCookie = "__Host-ft_session"

// Error codes of the API's own routes; the ones the groundwork answers with
// are in respond.go. All of them are listed in docs/API.md.
const (
	// 400: a field of the body (named in "field" where known) is missing,
	// malformed or not acceptable.
	CodeInvalidInput = "invalid-input"
	// 400: the new admin password is refused.
	CodePasswordTooShort = "password-too-short"
	CodePasswordTooLong  = "password-too-long"
	CodePasswordWeak     = "password-weak"
	// 403: the account's role does not allow it.
	CodeForbidden = "forbidden"
	// 403: only the author (or an administrator) may do this.
	CodeNotYours = "not-yours"
	// 403: the admin password was wrong; "retryAfter" says when the next
	// attempt is looked at.
	CodeWrongPassword = "wrong-password"
	// 403: this device may not set the account's first admin password;
	// that takes a new invite.
	CodeFreshLinkRequired = "fresh-link-required"
	// 409: refusals of the tree's rules.
	CodeCycle           = "cycle"
	CodeFamilyFull      = "family-full"
	CodeAlreadyLinked   = "already-linked"
	CodeNotLinked       = "not-linked"
	CodeChooseFamily    = "choose-family"
	CodeBothHaveParents = "both-have-parents"
	CodeUndoConflict    = "undo-conflict"
	CodePhotoGone       = "photo-gone"
	CodeNothingToUndo   = "nothing-to-undo"
	CodeTreeNotEmpty    = "tree-not-empty"
	// 409: refusals of the accounts' rules.
	CodeLastAdmin       = "last-admin"
	CodeAccountDisabled = "account-disabled"
	CodeTooManyAccounts = "too-many-accounts"
	CodeNoPassword      = "no-password"
	CodePersonTaken     = "person-taken"
	CodeNotAdmin        = "not-admin"
	// 429: an attempt during the wait after a wrong admin password.
	CodeTooManyAttempts = "too-many-attempts"
	// 503: the account data cannot be read, or the server is shutting down.
	CodeUnavailable = "unavailable"
	// 507: a revocation that is in effect but could not be written to disk.
	CodeNotSaved = "not-saved"
)

// Audit events the API writes besides those of the auth service, and the
// keys of their details. Details are route patterns, codes and ids, never
// a path, a name or anything from a body.
const (
	auditEventRefused   = "api-refused"  // a signed-in account was turned away by a route
	auditEventCSRF      = "csrf-refused" // a cross-origin or header-less request that changes something
	auditEventRateLimit = "rate-limited" // an account ran into its edit limit
	auditEventTreeStart = "tree-start"   // "start with yourself"

	auditDetailRoute    = "route"
	auditDetailReason   = "reason"
	auditDetailSuppress = "suppressed"
	auditDetailPerson   = "person"
	auditDetailLinked   = "linked"
)

const (
	// A key of the refusal budget gets this many audit entries at once and
	// then one per refusalAuditEvery. The key of the requests nobody is
	// signed in for (cross-origin, header-less) refills more slowly: one
	// per csrfAuditEvery.
	refusalAuditBurst   = 5
	refusalAuditEvery   = time.Minute
	csrfAuditEvery      = 10 * time.Minute
	refusalAuditMaxKeys = 1024
	csrfAuditKey        = "csrf"
	limitAuditPrefix    = "limit:"

	// maxSessionCookies is how many cookies of the session's name are
	// looked at in one request.
	maxSessionCookies = 3
)

// limit says which budget of the auth service a route draws on.
type limit int

const (
	limitNone limit = iota
	// limitEdit: the per-account budget for changes of the tree.
	limitEdit
	// limitJoin: the per-address budget for presses of the join button.
	limitJoin
	// limitUpload: the per-account budget for photo uploads.
	limitUpload
)

// rule is a check about the thing a request addresses, for the routes whose
// permission depends on more than the role: it runs in enforce, after the
// body has been read and before the handler.
type rule struct {
	// name appears in docs/API.md and in the tests of the matrix.
	name  string
	check func(c *call) error
}

// handler is what a route does once the request is allowed.
type handler struct {
	// decode reads the JSON body into call.in; nil for a route that takes
	// none (GET) and for one that reads a raw body itself.
	decode func(c *call) error
	// raw: the handler reads the request body itself (an upload). Only a
	// route with bodyTypes may.
	raw bool
	run func(c *call) (any, error)
}

// reads makes the handler of a route without a body.
func reads(fn func(c *call) (any, error)) handler { return handler{run: fn} }

// streams makes the handler of a route that reads its raw body itself, of
// one of the route's bodyTypes, with a size cap of its own (an upload).
func streams(fn func(c *call) (any, error)) handler { return handler{run: fn, raw: true} }

// takes makes the handler of a route with a JSON body of type T. The body
// is read here and nowhere else: one JSON object of at most MaxJSONBody
// bytes with no field T does not have ("{}" for a route that needs
// nothing).
func takes[T any](fn func(c *call, in *T) (any, error)) handler {
	return handler{
		decode: func(c *call) error {
			in := new(T)
			if err := ReadJSON(c.w, c.r, in); err != nil {
				return err
			}
			c.in = in
			return nil
		},
		run: func(c *call) (any, error) { return fn(c, c.in.(*T)) },
	}
}

// route is one line of the API's table.
type route struct {
	method string // GET or POST
	path   string // "/api/people/{id}"
	// role is the least role that may call the route; "" means anybody,
	// signed in or not (the anonymous surface).
	role auth.Role
	// stepUp: the route also needs the admin window (the admin password
	// entered on this device within the last 30 minutes).
	stepUp bool
	limit  limit
	rule   *rule
	h      handler
	// bodyTypes are the exact Content-Type values of a route that takes a
	// raw body instead of JSON (an upload; see accepts). Such a route has a
	// streams handler.
	bodyTypes []string
	// time, when set, replaces the server's read and write timeouts for the
	// route (an upload, a streamed download; see Limits).
	time Limits
	// noHead: a HEAD request is answered like a method the route does not
	// have (404 not-found), before anything runs. For downloads whose
	// handler does the whole work (an export, read in full and audited) for
	// a body that net/http would then throw away.
	noHead bool
}

func (rt *route) pattern() string { return rt.method + " " + rt.path }

// call is one request on its way through enforce and the handler.
type call struct {
	s  *Server
	w  http.ResponseWriter
	r  *http.Request
	rt *route
	// id is who the request comes from; nil on a route for anybody.
	id *auth.Identity
	// token is the value of the session cookie the browser sent, "" for
	// none. It is never logged and never leaves this package except to the
	// auth service.
	token string
	// in is the decoded body (a *T of takes[T]).
	in any
}

// answered is what a handler returns when it has written the response
// itself (the tree, with its ETag).
type answered struct{}

// serveRoute is the http.Handler of a route.
func (s *Server) serveRoute(rt *route) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if rt.noHead && r.Method == http.MethodHead {
			WriteError(w, &Error{Status: http.StatusNotFound, Code: CodeNotFound})
			return
		}
		c := &call{s: s, w: w, r: r, rt: rt}
		out, err := s.enforce(c)
		if err != nil {
			s.failCall(c, err)
			return
		}
		if _, done := out.(answered); done {
			return
		}
		WriteJSON(w, http.StatusOK, out)
	})
}

// enforce is the single place where a request is let through to a handler
// or turned away. See the comment at the top of the file for the order.
func (s *Server) enforce(c *call) (any, error) {
	rt := c.rt
	c.token = firstSessionCookie(c.r)

	// 1. Who, and 2. may they.
	if rt.role != "" {
		id, token, err := s.authenticate(c.r)
		if err != nil {
			return nil, err
		}
		c.id, c.token = id, token
		if id.Refresh {
			value := id.Token
			if value == "" {
				value = token
			}
			s.setSessionCookie(c.w, value, id.Expires)
		}
		if err := id.Require(rt.role); err != nil {
			s.auditRefusal(c, err)
			return nil, err
		}
		if rt.stepUp {
			if err := id.RequireStepUp(); err != nil {
				s.auditRefusal(c, err)
				return nil, err
			}
		}
	} else if rt.stepUp || rt.rule != nil || rt.limit == limitEdit || rt.limit == limitUpload {
		// A mistake in the table, not a request's fault.
		return nil, fmt.Errorf("httpd: route %s is open to anybody but has a step-up, a rule or an account's limit", rt.pattern())
	}

	// 3. How often.
	switch rt.limit {
	case limitEdit:
		if ok, wait := s.auth.AllowEdit(c.id.Account.ID); !ok {
			s.auditLimited(c)
			return nil, RateLimited(wait)
		}
	case limitUpload:
		if ok, wait := s.auth.AllowUpload(c.id.Account.ID); !ok {
			s.auditLimited(c)
			return nil, RateLimited(wait)
		}
	case limitJoin:
		ip := ""
		if addr, ok := ClientIP(c.r.Context()); ok {
			ip = addr.String()
		}
		if ok, wait := s.auth.AllowJoin(ip); !ok {
			return nil, RateLimited(wait)
		}
	}

	// 4. What. (A raw body is the handler's to read: it is of one of the
	// route's types, which guardAPI has checked.)
	takesBody := rt.h.decode != nil || rt.h.raw
	if takesBody == (rt.method == http.MethodGet) || (rt.h.decode != nil && rt.h.raw) || rt.h.raw != (len(rt.bodyTypes) > 0) {
		return nil, fmt.Errorf("httpd: route %s: a GET takes no body, every other method takes JSON or the raw body its types name", rt.pattern())
	}
	if rt.h.decode != nil {
		if err := rt.h.decode(c); err != nil {
			return nil, err
		}
	}

	// 5. This one.
	if rt.rule != nil {
		if err := rt.rule.check(c); err != nil {
			if errors.Is(err, auth.ErrForbidden) || errors.Is(err, auth.ErrStepUpRequired) {
				s.auditRefusal(c, err)
			}
			return nil, err
		}
	}
	return rt.h.run(c)
}

// --- the session cookie ----------------------------------------------------------

// firstSessionCookie returns the value of the session cookie, "" for none.
func firstSessionCookie(r *http.Request) string {
	if cs := r.CookiesNamed(SessionCookie); len(cs) > 0 {
		return cs[0].Value
	}
	return ""
}

// authenticate finds the session of a request. A browser sends one session
// cookie; should there be more of the name, the first few are tried in
// turn.
func (s *Server) authenticate(r *http.Request) (*auth.Identity, string, error) {
	for i, ck := range r.CookiesNamed(SessionCookie) {
		if i >= maxSessionCookies {
			break
		}
		id, err := s.auth.Authenticate(ck.Value)
		if err == nil {
			return id, ck.Value, nil
		}
		if !errors.Is(err, auth.ErrNoSession) {
			return nil, "", err
		}
	}
	return nil, "", auth.ErrNoSession
}

// recheck asks again, in the middle of a long request, whether its session
// still exists and its account may still call the route: enforce checks
// once, at the start, and an upload or a download can run for minutes. A
// device signed out, an account disabled or a role lowered meanwhile thus
// stops the request before it changes the tree or sends more of it. The
// admin window is not asked again (a download may outlast it; it was open
// when the request began). The cookie is left as enforce set it: a value
// offered here would be the one already sent, and the value the browser
// has moved on from must not be handed back to it.
func (s *Server) recheck(c *call) error {
	if c.rt.role == "" || c.id == nil {
		return nil
	}
	id, err := s.auth.Authenticate(c.token)
	if err == nil && id.Account.ID != c.id.Account.ID {
		err = auth.ErrNoSession
	}
	if err != nil {
		return err
	}
	if err := id.Require(c.rt.role); err != nil {
		s.auditRefusal(c, err)
		return err
	}
	c.id = id
	return nil
}

// setSessionCookie sends the session cookie: HttpOnly, Secure, SameSite=Lax,
// Path=/, no Domain. It lives in the browser for as long as the session
// would without further use.
func (s *Server) setSessionCookie(w http.ResponseWriter, value string, expires time.Time) {
	maxAge := int(expires.Sub(s.now()) / time.Second)
	if maxAge < 1 {
		maxAge = 1
	}
	replaceSessionCookie(w, &http.Cookie{
		Name:     SessionCookie,
		Value:    value,
		Path:     "/",
		Expires:  expires.UTC(),
		MaxAge:   maxAge,
		Secure:   true,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})
}

// clearSessionCookie makes the browser forget the session cookie.
func clearSessionCookie(w http.ResponseWriter) {
	replaceSessionCookie(w, &http.Cookie{
		Name:     SessionCookie,
		Value:    "",
		Path:     "/",
		Expires:  time.Unix(1, 0).UTC(),
		MaxAge:   -1,
		Secure:   true,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})
}

// replaceSessionCookie sets the cookie in place of one this response may
// already carry (enforce refreshes the cookie before a handler signs the
// device out or in).
func replaceSessionCookie(w http.ResponseWriter, c *http.Cookie) {
	h := w.Header()
	var keep []string
	for _, v := range h.Values("Set-Cookie") {
		if !strings.HasPrefix(v, SessionCookie+"=") {
			keep = append(keep, v)
		}
	}
	h.Del("Set-Cookie")
	for _, v := range keep {
		h.Add("Set-Cookie", v)
	}
	if v := c.String(); v != "" {
		h.Add("Set-Cookie", v)
	}
}

// --- errors ----------------------------------------------------------------------

// failCall answers a request with the API error for err. What is not a
// refusal the client can act on is logged, with the route's pattern only.
func (s *Server) failCall(c *call, err error) {
	e := apiError(err)
	if e.Status >= http.StatusInternalServerError && e.Code == CodeInternal {
		text := err.Error()
		if len(text) > 300 {
			text = text[:300]
		}
		s.log.Error("api: request failed", "route", c.rt.pattern(), "err", text)
	}
	WriteError(c.w, e)
}

// apiError maps the errors of the services to the API's answers. The table
// of codes is in docs/API.md.
func apiError(err error) *Error {
	var (
		own     *Error
		stale   *tree.StaleError
		retry   *auth.RetryError
		invalid *auth.InvalidError
		field   *tree.FieldError
	)
	after := func() time.Duration {
		if errors.As(err, &retry) {
			return max(retry.After, time.Second)
		}
		return time.Second
	}
	switch {
	case err == nil:
		return &Error{Status: http.StatusInternalServerError, Code: CodeInternal}
	case errors.As(err, &own):
		return own

	// Who and what they may.
	case errors.Is(err, auth.ErrNoSession):
		return NewError(http.StatusUnauthorized, CodeNotSignedIn)
	case errors.Is(err, auth.ErrStepUpRequired):
		return NewError(http.StatusForbidden, CodeStepUpRequired)
	case errors.Is(err, auth.ErrNotYours):
		return NewError(http.StatusForbidden, CodeNotYours)
	case errors.Is(err, auth.ErrWrongPassword):
		return &Error{Status: http.StatusForbidden, Code: CodeWrongPassword, RetryAfter: after()}
	case errors.Is(err, auth.ErrFreshLinkRequired):
		return NewError(http.StatusForbidden, CodeFreshLinkRequired)
	case errors.Is(err, auth.ErrForbidden):
		return NewError(http.StatusForbidden, CodeForbidden)
	case errors.Is(err, auth.ErrTooSoon):
		return &Error{Status: http.StatusTooManyRequests, Code: CodeTooManyAttempts, RetryAfter: after()}

	// The tree.
	case errors.As(err, &stale):
		return NewError(http.StatusConflict, CodeStaleRevision, "rev", stale.Current)
	case errors.Is(err, tree.ErrReadOnly):
		return NewError(http.StatusServiceUnavailable, CodeNeedsAdmin)
	case errors.Is(err, tree.ErrClosed):
		return NewError(http.StatusServiceUnavailable, CodeUnavailable)
	case errors.Is(err, tree.ErrNotFound):
		return NewError(http.StatusNotFound, CodeNotFound)
	case errors.As(err, &field):
		// A field of a person's facts: the form shows its message there.
		return NewError(http.StatusBadRequest, CodeInvalidInput, "field", field.Field)
	case errors.Is(err, tree.ErrInvalid):
		return NewError(http.StatusBadRequest, CodeInvalidInput)
	case errors.Is(err, tree.ErrCycle):
		return NewError(http.StatusConflict, CodeCycle)
	case errors.Is(err, tree.ErrFull):
		return NewError(http.StatusConflict, CodeFamilyFull)
	case errors.Is(err, tree.ErrAlreadyLinked):
		return NewError(http.StatusConflict, CodeAlreadyLinked)
	case errors.Is(err, tree.ErrNotLinked):
		return NewError(http.StatusConflict, CodeNotLinked)
	case errors.Is(err, tree.ErrChoose):
		return NewError(http.StatusConflict, CodeChooseFamily)
	case errors.Is(err, tree.ErrBothHaveParents):
		return NewError(http.StatusConflict, CodeBothHaveParents)
	case errors.Is(err, tree.ErrPhotoGone):
		return NewError(http.StatusConflict, CodePhotoGone)
	case errors.Is(err, tree.ErrConflict):
		return NewError(http.StatusConflict, CodeUndoConflict)
	case errors.Is(err, tree.ErrNothingToUndo):
		return NewError(http.StatusConflict, CodeNothingToUndo)
	case errors.Is(err, tree.ErrNotEmpty):
		return NewError(http.StatusConflict, CodeTreeNotEmpty)

	// Accounts.
	case errors.Is(err, auth.ErrNotFound):
		return NewError(http.StatusNotFound, CodeNotFound)
	case errors.As(err, &invalid):
		return NewError(http.StatusBadRequest, CodeInvalidInput, "field", invalid.Field)
	case errors.Is(err, auth.ErrInvalid):
		return NewError(http.StatusBadRequest, CodeInvalidInput)
	case errors.Is(err, auth.ErrPasswordTooShort):
		return NewError(http.StatusBadRequest, CodePasswordTooShort, "min", auth.MinPasswordLen)
	case errors.Is(err, auth.ErrPasswordTooLong):
		return NewError(http.StatusBadRequest, CodePasswordTooLong, "max", auth.MaxPasswordLen)
	case errors.Is(err, auth.ErrPasswordWeak):
		return NewError(http.StatusBadRequest, CodePasswordWeak)
	case errors.Is(err, auth.ErrLastAdmin):
		return NewError(http.StatusConflict, CodeLastAdmin)
	case errors.Is(err, auth.ErrAccountDisabled):
		return NewError(http.StatusConflict, CodeAccountDisabled)
	case errors.Is(err, auth.ErrTooMany):
		return NewError(http.StatusConflict, CodeTooManyAccounts)
	case errors.Is(err, auth.ErrNoPassword):
		return NewError(http.StatusConflict, CodeNoPassword)
	case errors.Is(err, auth.ErrNotAdmin):
		return NewError(http.StatusConflict, CodeNotAdmin)
	case errors.Is(err, auth.ErrUnavailable):
		return NewError(http.StatusServiceUnavailable, CodeUnavailable)

	// Storage. A revocation that is in effect but not on disk comes first:
	// it wraps the store's error.
	case errors.Is(err, auth.ErrUnsaved):
		return NewError(http.StatusInsufficientStorage, CodeNotSaved)
	case store.IsFull(err), errors.Is(err, tree.ErrTreeTooLarge):
		// (A tree file that would outgrow what is read back at the next
		// start: the tree's own room is full.)
		return NewError(http.StatusInsufficientStorage, CodeStorageFull)
	}
	return &Error{Status: http.StatusInternalServerError, Code: CodeInternal}
}

// invalidField is the 400 for a field of the body.
func invalidField(field string) *Error {
	return NewError(http.StatusBadRequest, CodeInvalidInput, "field", field)
}

// --- the audit log ---------------------------------------------------------------

// auditBudget keeps refusals from flooding the audit log: each key (an
// account, or all cross-origin requests together) gets a few entries at
// once and then one a minute (one every ten minutes for the cross-origin
// ones, which anybody can cause); what is left out is counted and reported
// with the next entry that is written.
type auditBudget struct {
	limiter    *auth.Limiter
	anonymous  *auth.Limiter
	mu         sync.Mutex
	suppressed map[string]int
	dropped    atomic.Int64
}

func newAuditBudget(now func() time.Time) *auditBudget {
	return &auditBudget{
		limiter:    auth.NewLimiter(auth.Rate{Burst: refusalAuditBurst, Every: refusalAuditEvery}, refusalAuditMaxKeys, now),
		anonymous:  auth.NewLimiter(auth.Rate{Burst: refusalAuditBurst, Every: csrfAuditEvery}, 1, now),
		suppressed: map[string]int{},
	}
}

// take reports whether an entry may be written for key, and how many were
// left out for it since the last one.
func (b *auditBudget) take(key string) (ok bool, suppressed int) {
	if key == csrfAuditKey {
		ok, _ = b.anonymous.Allow(key)
	} else {
		ok, _ = b.limiter.Allow(key)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if !ok {
		if len(b.suppressed) < refusalAuditMaxKeys || b.suppressed[key] > 0 {
			b.suppressed[key]++
		}
		b.dropped.Add(1)
		return false, 0
	}
	suppressed = b.suppressed[key]
	delete(b.suppressed, key)
	return true, suppressed
}

// auditRefusal records that a signed-in account was refused by a route: a
// viewer who tried to change something, an administrator without the admin
// window. Route pattern and code only, never the path or the body.
func (s *Server) auditRefusal(c *call, err error) {
	if c.id == nil {
		return
	}
	s.auditBudgeted(c.id.Account.ID, c.id.Actor(), auditEventRefused, c.rt.pattern(), apiError(err).Code)
}

// auditLimited records that an account ran into its edit limit.
func (s *Server) auditLimited(c *call) {
	s.auditBudgeted(limitAuditPrefix+c.id.Account.ID, c.id.Actor(), auditEventRateLimit, c.rt.pattern(), CodeRateLimited)
}

func (s *Server) auditBudgeted(key string, by auth.Actor, event, pattern, reason string) {
	ok, suppressed := s.refusals.take(key)
	if !ok {
		return
	}
	detail := map[string]string{auditDetailRoute: pattern, auditDetailReason: reason}
	if suppressed > 0 {
		detail[auditDetailSuppress] = fmt.Sprint(suppressed)
	}
	if err := s.auth.Audit(by, event, auth.OutcomeRefused, "", detail); err != nil {
		s.log.Warn("api: audit entry refused", "event", event, "err", err)
	}
}

// auditCSRF records a request under /api that changes something and was
// turned away by guardAPI: it came from another site, or without the
// application's header. Nobody is signed in at that point; the entry has no
// actor.
func (s *Server) auditCSRF(pattern, code string) {
	if s.auth == nil {
		return
	}
	s.auditBudgeted(csrfAuditKey, auth.Actor{}, auditEventCSRF, pattern, code)
}
