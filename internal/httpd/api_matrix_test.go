package httpd

import (
	"encoding/json"
	"net/http"
	"sort"
	"strings"
	"testing"
	"time"

	"familytree/internal/auth"
	"familytree/internal/media/mediatest"
	"familytree/internal/tree"
)

// The auth matrix: every route of the API x {no proxy secret, anonymous,
// viewer, editor, admin, admin with the admin window open, a device that
// signed out, a session that ran out, a disabled account, an editor made a
// viewer after signing in, an administrator with the window open made an
// editor}. The routes come from the server's own table, the expected answer
// from the table's columns, and wantTable pins the columns themselves, so
// that neither a new route nor a loosened one gets past unnoticed. The
// routes outside the table (the health probe, the app, the API's 404) are
// pinned by TestEveryRegisteredRouteIsInTheMatrix.

type actor int

const (
	actNoSecret actor = iota
	actAnonymous
	actViewer
	actEditor
	actAdmin
	actAdminStepUp
	// A browser that still sends the cookie of a device that was signed
	// out, of a session that ran out (180 days unused), of an account that
	// was disabled after it signed in: each is nobody.
	actSignedOut
	actExpired
	actDisabled
	// Roles lowered while the device stays signed in: the new role applies
	// to the very next request, and an open admin window closes.
	actEditorMadeViewer
	actAdminMadeEditor
)

var actors = []actor{actNoSecret, actAnonymous, actViewer, actEditor, actAdmin, actAdminStepUp,
	actSignedOut, actExpired, actDisabled, actEditorMadeViewer, actAdminMadeEditor}

func (a actor) String() string {
	return [...]string{"no proxy secret", "anonymous", "viewer", "editor", "admin", "admin + step-up",
		"signed-out device", "expired session", "disabled account", "editor made viewer",
		"admin + step-up made editor"}[a]
}

// like is the actor of the first six whose answers a must get.
func (a actor) like() actor {
	switch a {
	case actSignedOut, actExpired, actDisabled:
		return actAnonymous
	case actEditorMadeViewer:
		return actViewer
	case actAdminMadeEditor:
		return actEditor
	}
	return a
}

func (a actor) role() auth.Role {
	switch a {
	case actViewer:
		return auth.RoleViewer
	case actEditor:
		return auth.RoleEditor
	case actAdmin, actAdminStepUp:
		return auth.RoleAdmin
	}
	return ""
}

// wantTable is the contract: who may call what. A route that is not here,
// or is here with other words, fails TestRouteTableIsTheContract.
var wantTable = map[string]string{
	"GET /api/public": "anybody",
	"POST /api/join":  "anybody join-limit",

	"GET /api/me":       "viewer",
	"POST /api/me":      "viewer",
	"POST /api/signout": "viewer",

	"GET /api/tree":        "viewer",
	"GET /api/people/{id}": "viewer",

	"POST /api/people/{id}":           "editor edit-limit",
	"POST /api/people/{id}/relatives": "editor edit-limit",
	"POST /api/people/{id}/delete":    "editor edit-limit rule:own-person",
	"POST /api/families/{id}":         "editor edit-limit",
	"POST /api/families/{id}/remove":  "editor edit-limit",
	"POST /api/undo":                  "editor edit-limit rule:own-change",
	"POST /api/tree/start":            "admin step-up edit-limit",

	"POST /api/media/upload":              "editor upload-limit",
	"GET /api/media/{id}":                 "viewer",
	"GET /api/media/{id}/thumb":           "viewer",
	"GET /api/media/{id}/avatar":          "viewer",
	"GET /api/people/{id}/photos":         "viewer",
	"POST /api/people/{id}/photos":        "editor edit-limit",
	"POST /api/people/{id}/photos/main":   "editor edit-limit",
	"POST /api/people/{id}/photos/remove": "editor edit-limit",
	"POST /api/people/{id}/photos/order":  "editor edit-limit",

	"GET /api/admin/stepup":           "admin",
	"POST /api/admin/stepup":          "admin",
	"POST /api/admin/stepup/password": "admin",
	"POST /api/admin/stepup/end":      "admin",

	"GET /api/admin/accounts":                                "admin step-up",
	"POST /api/admin/accounts":                               "admin step-up",
	"GET /api/admin/accounts/{id}":                           "admin step-up",
	"POST /api/admin/accounts/{id}":                          "admin step-up",
	"POST /api/admin/accounts/{id}/role":                     "admin step-up",
	"POST /api/admin/accounts/{id}/disable":                  "admin step-up",
	"POST /api/admin/accounts/{id}/enable":                   "admin step-up",
	"POST /api/admin/accounts/{id}/invite":                   "admin step-up",
	"POST /api/admin/accounts/{id}/invite/end":               "admin step-up",
	"POST /api/admin/accounts/{id}/devices/{device}/signout": "admin step-up",
	"POST /api/admin/accounts/{id}/password/clear":           "admin step-up",

	"GET /api/admin/notices":       "admin",
	"POST /api/admin/notices/read": "admin step-up",
	"GET /api/admin/settings":      "admin step-up",
	"POST /api/admin/settings":     "admin step-up",
	"GET /api/admin/audit":         "admin step-up",

	"POST /api/admin/import":            "admin step-up",
	"POST /api/admin/import/confirm":    "admin step-up edit-limit",
	"GET /api/admin/export":             "admin step-up",
	"GET /api/admin/history":            "admin step-up",
	"POST /api/admin/history/revert":    "admin step-up edit-limit",
	"GET /api/admin/snapshots":          "admin step-up",
	"POST /api/admin/snapshots":         "admin step-up edit-limit",
	"POST /api/admin/snapshots/restore": "admin step-up edit-limit",
	"GET /api/admin/snapshots/{name}":   "admin step-up",
	"POST /api/admin/repair":            "admin step-up edit-limit",
	"GET /api/admin/trash":              "admin step-up",
	"GET /api/admin/trash/{id}":         "admin step-up",
	"POST /api/admin/trash/restore":     "admin step-up edit-limit",
	"POST /api/admin/trash/purge":       "admin step-up edit-limit",
	"POST /api/admin/media/sweep":       "admin step-up edit-limit",
	"GET /api/admin/status":             "admin",
	"GET /api/admin/storage":            "admin",
	"GET /api/about":                    "viewer",
}

func describe(rt *route) string {
	words := []string{"anybody"}
	if rt.role != "" {
		words[0] = string(rt.role)
	}
	if rt.stepUp {
		words = append(words, "step-up")
	}
	switch rt.limit {
	case limitEdit:
		words = append(words, "edit-limit")
	case limitJoin:
		words = append(words, "join-limit")
	case limitUpload:
		words = append(words, "upload-limit")
	}
	if rt.rule != nil {
		words = append(words, "rule:"+rt.rule.name)
	}
	return strings.Join(words, " ")
}

func TestRouteTableIsTheContract(t *testing.T) {
	e := newAPIEnv(t, envOptions{})
	seen := map[string]bool{}
	for i := range e.srv.table {
		rt := &e.srv.table[i]
		p := rt.pattern()
		if seen[p] {
			t.Errorf("%s is in the table twice", p)
		}
		seen[p] = true
		want, ok := wantTable[p]
		switch {
		case !ok:
			t.Errorf("%s (%s) is not in wantTable: add it there, to the matrix samples and to docs/API.md", p, describe(rt))
		case describe(rt) != want:
			t.Errorf("%s: the table says %q, the contract %q", p, describe(rt), want)
		}
		// Everything that changes something is a POST with a JSON body;
		// everything under /api/admin needs the admin role.
		if strings.HasPrefix(rt.path, "/api/admin/") && rt.role != auth.RoleAdmin {
			t.Errorf("%s is under /api/admin but open to %q", p, rt.role)
		}
		if rt.stepUp && rt.role != auth.RoleAdmin {
			t.Errorf("%s needs the admin window without needing the admin role", p)
		}
		if rt.limit == limitEdit && !rt.role.AtLeast(auth.RoleEditor) {
			t.Errorf("%s counts as an edit but is open to %q", p, rt.role)
		}
	}
	for p := range wantTable {
		if !seen[p] {
			t.Errorf("%s is in the contract but not in the table", p)
		}
	}
	// No API route is registered past the table (and so past enforce).
	for p := range e.srv.api {
		if !seen[p] {
			t.Errorf("%s is registered as an API route but is not in the table", p)
		}
	}
	// The anonymous surface is exactly these two.
	var open []string
	for i := range e.srv.table {
		if e.srv.table[i].role == "" {
			open = append(open, e.srv.table[i].pattern())
		}
	}
	sort.Strings(open)
	if got := strings.Join(open, ", "); got != "GET /api/public, POST /api/join" {
		t.Errorf("routes that need no session: %s", got)
	}
}

// fixedRoutes are the routes registered outside the API's table, each with
// a request and what every caller who came through the proxy gets for it,
// signed in or not: none of them looks at a session.
var fixedRoutes = map[string]struct {
	path   string
	status int
	ctype  string
}{
	"GET /healthz": {path: "/healthz", status: http.StatusOK, ctype: "text/plain; charset=utf-8"},
	"/api/":        {path: "/api/nothing", status: http.StatusNotFound, ctype: "application/json"},
	"/":            {path: "/", status: http.StatusOK, ctype: "text/html; charset=utf-8"},
}

// patternRecorder is a router that only lists what is registered on it.
type patternRecorder struct{ patterns []string }

func (p *patternRecorder) Handle(pattern string, _ http.Handler) {
	p.patterns = append(p.patterns, pattern)
}

// Every pattern the server registers is either a row of the API's table
// (and so of wantTable and TestAuthMatrix) or one of fixedRoutes. A route
// put on the router any other way fails here until it has a row, and the
// fixed routes answer every caller as listed, without the proxy secret
// with the bare 403.
func TestEveryRegisteredRouteIsInTheMatrix(t *testing.T) {
	rec := &patternRecorder{}
	newAPIEnv(t, envOptions{}).srv.routes(rec)
	seen := map[string]bool{}
	for _, p := range rec.patterns {
		if seen[p] {
			t.Errorf("%s is registered twice", p)
		}
		seen[p] = true
		_, inTable := wantTable[p]
		_, fixed := fixedRoutes[p]
		if !inTable && !fixed {
			t.Errorf("%s is registered but has no row in the matrix: add it to the API's table "+
				"(api_routes.go, wantTable, the samples, docs/API.md) or to fixedRoutes", p)
		}
	}
	for p := range wantTable {
		if !seen[p] {
			t.Errorf("%s is in wantTable but not registered", p)
		}
	}
	for p := range fixedRoutes {
		if !seen[p] {
			t.Errorf("%s is in fixedRoutes but not registered", p)
		}
	}

	w := newWorld(t, false)
	for p, fr := range fixedRoutes {
		for _, a := range actors {
			r := w.send(&route{method: http.MethodGet}, sample{path: fr.path}, a)
			if a == actNoSecret {
				if r.status != http.StatusForbidden || r.raw != "forbidden\n" {
					t.Errorf("%s as %s: %d %q, want a bare 403", p, a, r.status, r.raw)
				}
				continue
			}
			if r.status != fr.status || r.header.Get("Content-Type") != fr.ctype {
				t.Errorf("%s as %s: %d %s, want %d %s", p, a, r.status, r.header.Get("Content-Type"), fr.status, fr.ctype)
			}
			// Nothing outside the API signs a device in or out.
			if r.setCookie != nil && a.like() == actAnonymous {
				t.Errorf("%s as %s: a cookie was set", p, a)
			}
			// A method that changes something is not taken anywhere here,
			// also not from the application's own page.
			post := w.send(&route{method: http.MethodPost}, sample{path: fr.path, body: func() any { return map[string]any{} }}, a)
			want := http.StatusMethodNotAllowed
			if p == "/api/" {
				want = http.StatusNotFound
			}
			if post.status != want {
				t.Errorf("%s as %s, POST: %d, want %d", p, a, post.status, want)
			}
		}
	}
}

// world is a site with one browser per actor and things to address.
type world struct {
	e       *apiEnv
	clients map[actor]*client
	// target is an editor's account, signed in on one device.
	target, targetDevice string
	// guestToken is the working invite of an account nobody has opened.
	guestToken string
	// family is a family the home person is a partner in.
	family string
	// photo is a stored photo of the home person (not the main one), spare
	// a stored photo nobody has, homePhoto the home person's main photo,
	// trashed a photo in the trash.
	photo, spare, homePhoto, trashed string
	// importToken is the token of the import a sample analysed.
	importToken string
}

func newWorld(t *testing.T, emptyTree bool) *world {
	t.Helper()
	opt := envOptions{fixture: "small"}
	if emptyTree {
		opt.fixture = ""
	}
	e := newAPIEnv(t, opt)
	w := &world{e: e, clients: map[actor]*client{}}
	_, token := e.bootstrap("Kovács Géza")
	up := e.join(token, uaWindows)
	up.post("/api/admin/stepup/password", map[string]string{"new": adminPassword}).ok()
	w.clients[actAdminStepUp] = up
	// The same administrator on a second device: no admin window there.
	w.clients[actAdmin] = e.join(token, uaPixel)
	// A session that runs out: unused for longer than auth.SessionIdle,
	// while the administrator's two devices are used now and then and so
	// stay signed in. The admin window is opened again afterwards.
	expired := e.member(up, "Fekete Ottó", auth.RoleEditor, uaWindows)
	for _, step := range []time.Duration{auth.SessionIdle / 2, auth.SessionIdle/2 + day} {
		e.clock.Add(step)
		up.get("/api/me").ok()
		w.clients[actAdmin].get("/api/me").ok()
	}
	expired.get("/api/me").refused(http.StatusUnauthorized, CodeNotSignedIn)
	up.post("/api/admin/stepup", map[string]string{"password": adminPassword}).ok()
	w.clients[actExpired] = expired

	w.clients[actEditor] = e.member(up, "Nagy Réka", auth.RoleEditor, uaWindows)
	w.clients[actViewer] = e.member(up, "Tóth Bence", auth.RoleViewer, uaIPhone)
	w.clients[actAnonymous] = e.browser(uaWindows)
	w.clients[actNoSecret] = e.browser(uaWindows)

	// A device that signed out, its cookie kept.
	out := e.member(up, "Pintér Zsuzsa", auth.RoleEditor, uaPixel)
	cookie := out.cookie
	out.post("/api/signout", nil).ok()
	out.cookie = cookie
	w.clients[actSignedOut] = out

	// An account disabled while its device is signed in.
	disabled := e.member(up, "Balogh Imre", auth.RoleEditor, uaIPhone)
	up.post("/api/admin/accounts/"+disabled.account+"/disable", nil).ok()
	w.clients[actDisabled] = disabled

	// An editor made a viewer, signed in all along.
	viewerNow := e.member(up, "Lakatos Erika", auth.RoleEditor, uaWindows)
	viewerNow.get("/api/me").ok()
	up.post("/api/admin/accounts/"+viewerNow.account+"/role", map[string]string{"role": "viewer"}).ok()
	w.clients[actEditorMadeViewer] = viewerNow

	// A second administrator with the admin window open, made an editor.
	_, adminToken := e.invite(up, "Kertész Pál", auth.RoleAdmin)
	editorNow := e.join(adminToken, uaPixel)
	editorNow.post("/api/admin/stepup/password", map[string]string{"new": otherPassword}).ok()
	editorNow.get("/api/admin/accounts").ok()
	up.post("/api/admin/accounts/"+editorNow.account+"/role", map[string]string{"role": "editor"}).ok()
	w.clients[actAdminMadeEditor] = editorNow

	target := e.member(up, "Szabó Ilona", auth.RoleEditor, uaPixel)
	w.target = target.account
	var detail accountDetailJSON
	up.get("/api/admin/accounts/" + w.target).ok().into(&detail)
	if len(detail.Devices) != 1 {
		t.Fatalf("the target account has %d devices", len(detail.Devices))
	}
	w.targetDevice = detail.Devices[0].ID
	_, w.guestToken = e.invite(up, "Vendég Béla", auth.RoleEditor)

	if !emptyTree {
		p, ok := e.tree.Person(homePerson)
		if !ok || len(p.Fams) == 0 {
			t.Fatalf("the fixture's home person has no family: %+v", p)
		}
		w.family = p.Fams[0]
		if len(p.Photos) == 0 {
			t.Fatalf("the fixture's home person has no photo: %+v", p)
		}
		w.homePhoto = p.Photos[0].ID
		w.photo = e.storePhoto(mediatest.Quadrants(64, 48))
		w.spare = e.storePhoto(mediatest.Quadrants(48, 64))
		if _, err := e.tree.Apply("cli", tree.AnyRev, func(tr *tree.Tree) (tree.ChangeSet, error) {
			return tr.AddPhoto(homePerson, w.photo)
		}); err != nil {
			t.Fatal(err)
		}
		w.trashed = e.storePhoto(mediatest.Quadrants(32, 32))
		for _, op := range []func(tr *tree.Tree) (tree.ChangeSet, error){
			func(tr *tree.Tree) (tree.ChangeSet, error) { return tr.AddPhoto(homePerson, w.trashed) },
			func(tr *tree.Tree) (tree.ChangeSet, error) { return tr.RemovePhoto(homePerson, w.trashed) },
		} {
			if _, err := e.tree.Apply("cli", tree.AnyRev, op); err != nil {
				t.Fatal(err)
			}
		}
		if !e.tree.InTrash(w.trashed) {
			t.Fatalf("the removed photo is not in the trash")
		}
	}
	return w
}

// smallGedcom is a GEDCOM file of two invented people.
const smallGedcom = "0 HEAD\n1 GEDC\n2 VERS 5.5.1\n1 CHAR UTF-8\n0 @I1@ INDI\n1 NAME Ilona /Kovács/\n1 SEX F\n" +
	"0 @I2@ INDI\n1 NAME Péter /Kovács/\n1 SEX M\n0 TRLR\n"

// snapshot is everything a refused request must leave alone.
func (w *world) snapshot() string {
	w.e.t.Helper()
	accounts := w.e.auth.Accounts()
	for i := range accounts {
		// When an account was last seen is not a change of the site.
		accounts[i].LastSeen = time.Time{}
	}
	b, err := json.Marshal(map[string]any{
		"rev":      w.e.tree.Rev(),
		"accounts": accounts,
		"contact":  w.e.auth.Contact(),
		"notices":  w.e.auth.Notices(0),
	})
	if err != nil {
		w.e.t.Fatal(err)
	}
	return string(b)
}

// sample is a request that a caller with every right gets a 200 for.
type sample struct {
	path string
	// body is nil for a GET.
	body func() any
	// prepare runs as the caller before the request (an undo needs a
	// change to take back).
	prepare func(c *client)
	// emptyTree: the request needs a site without a tree.
	emptyTree bool
	// opts change the request (the Content-Type of an upload).
	opts []reqOpt
}

func (w *world) samples() map[string]sample {
	rev := func() int64 { return w.e.rev() }
	nothing := func() any { return map[string]any{} }
	account := "/api/admin/accounts/" + w.target
	snapshot := ""
	if list, err := w.e.tree.Snapshots(); err == nil && len(list) > 0 {
		snapshot = list[len(list)-1].Name
	}
	return map[string]sample{
		"GET /api/public": {path: "/api/public"},
		"POST /api/join":  {path: "/api/join", body: func() any { return map[string]any{"token": w.guestToken} }},

		"GET /api/me":       {path: "/api/me"},
		"POST /api/me":      {path: "/api/me", body: func() any { return map[string]any{"lang": "en", "textSize": "large"} }},
		"POST /api/signout": {path: "/api/signout", body: nothing},

		"GET /api/tree":        {path: "/api/tree"},
		"GET /api/people/{id}": {path: "/api/people/" + homePerson},

		"POST /api/people/{id}": {path: "/api/people/" + homePerson, body: func() any {
			return map[string]any{"rev": rev(), "facts": map[string]any{"given": "Rékuska"}}
		}},
		"POST /api/people/{id}/relatives": {path: "/api/people/" + homePerson + "/relatives", body: func() any {
			return map[string]any{"rev": rev(), "relation": "child", "new": map[string]any{"given": "Zsófia", "surname": "Kovács"}}
		}},
		// The home person came with the import: nobody here added her.
		"POST /api/people/{id}/delete": {path: "/api/people/" + homePerson + "/delete", body: func() any {
			return map[string]any{"rev": rev()}
		}},
		"POST /api/families/{id}": {path: "/api/families/" + w.family, body: func() any {
			return map[string]any{"rev": rev(), "married": true, "date": map[string]any{"y": 1991, "m": 6}}
		}},
		"POST /api/families/{id}/remove": {path: "/api/families/" + w.family + "/remove", body: func() any {
			return map[string]any{"rev": rev(), "person": homePerson}
		}},
		"POST /api/undo": {path: "/api/undo", body: func() any { return map[string]any{"seq": 0} },
			prepare: func(c *client) {
				c.post("/api/people/"+homePerson, map[string]any{"rev": rev(), "facts": map[string]any{"note": "Szeret kertészkedni."}}).ok()
			}},
		"POST /api/tree/start": {path: "/api/tree/start", emptyTree: true, body: func() any {
			return map[string]any{"facts": map[string]any{"given": "Géza", "surname": "Kovács", "sex": "M"}}
		}},

		"POST /api/media/upload": {path: "/api/media/upload?person=" + homePerson + "&rotate=90",
			body: func() any { return mediatest.PNG(mediatest.Quadrants(40, 30)) }, opts: []reqOpt{header("Content-Type", "image/png")}},
		"GET /api/media/{id}":         {path: "/api/media/" + w.photo},
		"GET /api/media/{id}/thumb":   {path: "/api/media/" + w.photo + "/thumb"},
		"GET /api/media/{id}/avatar":  {path: "/api/media/" + w.photo + "/avatar"},
		"GET /api/people/{id}/photos": {path: "/api/people/" + homePerson + "/photos"},
		"POST /api/people/{id}/photos": {path: "/api/people/" + homePerson + "/photos", body: func() any {
			return map[string]any{"rev": rev(), "photo": w.spare}
		}},
		"POST /api/people/{id}/photos/main": {path: "/api/people/" + homePerson + "/photos/main", body: func() any {
			return map[string]any{"rev": rev(), "photo": w.photo}
		}},
		"POST /api/people/{id}/photos/remove": {path: "/api/people/" + homePerson + "/photos/remove", body: func() any {
			return map[string]any{"rev": rev(), "photo": w.photo}
		}},
		"POST /api/people/{id}/photos/order": {path: "/api/people/" + homePerson + "/photos/order", body: func() any {
			return map[string]any{"rev": rev(), "photos": []string{w.photo, w.homePhoto}}
		}},

		"GET /api/admin/stepup": {path: "/api/admin/stepup"},
		"POST /api/admin/stepup": {path: "/api/admin/stepup", body: func() any {
			return map[string]any{"password": adminPassword}
		}},
		"POST /api/admin/stepup/password": {path: "/api/admin/stepup/password", body: func() any {
			return map[string]any{"current": adminPassword, "new": otherPassword}
		}},
		"POST /api/admin/stepup/end": {path: "/api/admin/stepup/end", body: nothing},

		"GET /api/admin/accounts": {path: "/api/admin/accounts"},
		"POST /api/admin/accounts": {path: "/api/admin/accounts", body: func() any {
			return map[string]any{"name": "Varga Lili", "role": "viewer", "lang": "hu", "textSize": "large"}
		}},
		"GET /api/admin/accounts/{id}": {path: account},
		"POST /api/admin/accounts/{id}": {path: account, body: func() any {
			return map[string]any{"name": "Szabóné Kiss Ilona", "lang": "en"}
		}},
		"POST /api/admin/accounts/{id}/role":                     {path: account + "/role", body: func() any { return map[string]any{"role": "viewer"} }},
		"POST /api/admin/accounts/{id}/disable":                  {path: account + "/disable", body: nothing},
		"POST /api/admin/accounts/{id}/enable":                   {path: account + "/enable", body: nothing},
		"POST /api/admin/accounts/{id}/invite":                   {path: account + "/invite", body: nothing},
		"POST /api/admin/accounts/{id}/invite/end":               {path: account + "/invite/end", body: nothing},
		"POST /api/admin/accounts/{id}/devices/{device}/signout": {path: account + "/devices/" + w.targetDevice + "/signout", body: nothing},
		// Only an administrator has an admin password to remove.
		"POST /api/admin/accounts/{id}/password/clear": {path: account + "/password/clear", body: nothing,
			prepare: func(c *client) { c.post(account+"/role", map[string]any{"role": "admin"}).ok() }},

		"GET /api/admin/notices":       {path: "/api/admin/notices"},
		"POST /api/admin/notices/read": {path: "/api/admin/notices/read", body: func() any { return map[string]any{"all": true} }},
		"GET /api/admin/settings":      {path: "/api/admin/settings"},
		"POST /api/admin/settings": {path: "/api/admin/settings", body: func() any {
			return map[string]any{"contact": map[string]any{"name": "Kovács Géza", "phone": "+36 30 123 4567"}}
		}},
		"GET /api/admin/audit": {path: "/api/admin/audit?limit=20"},

		"POST /api/admin/import": {path: "/api/admin/import", body: func() any { return []byte(smallGedcom) },
			opts: []reqOpt{header("Content-Type", "application/x-gedcom")}},
		"POST /api/admin/import/confirm": {path: "/api/admin/import/confirm",
			body: func() any { return map[string]any{"token": w.importToken} },
			prepare: func(c *client) {
				var plan importPlanJSON
				c.call(http.MethodPost, "/api/admin/import", []byte(smallGedcom), header("Content-Type", "application/x-gedcom")).ok().into(&plan)
				w.importToken = plan.Token
			}},
		"GET /api/admin/export":  {path: "/api/admin/export?format=zip"},
		"GET /api/admin/history": {path: "/api/admin/history?limit=10"},
		"POST /api/admin/history/revert": {path: "/api/admin/history/revert", body: func() any {
			return map[string]any{"account": w.target, "since": "2026-01-01T00:00:00Z", "dryRun": true}
		}},
		"GET /api/admin/snapshots":  {path: "/api/admin/snapshots"},
		"POST /api/admin/snapshots": {path: "/api/admin/snapshots", body: nothing},
		"POST /api/admin/snapshots/restore": {path: "/api/admin/snapshots/restore", body: func() any {
			return map[string]any{"snapshot": snapshot}
		}},
		"GET /api/admin/snapshots/{name}": {path: "/api/admin/snapshots/" + snapshot},
		"POST /api/admin/repair":          {path: "/api/admin/repair", body: nothing},
		"GET /api/admin/trash":            {path: "/api/admin/trash"},
		"GET /api/admin/trash/{id}":       {path: "/api/admin/trash/" + w.trashed},
		"POST /api/admin/trash/restore": {path: "/api/admin/trash/restore", body: func() any {
			return map[string]any{"rev": rev(), "photo": w.trashed, "person": homePerson}
		}},
		"POST /api/admin/trash/purge": {path: "/api/admin/trash/purge", body: func() any { return map[string]any{"all": true} }},
		"POST /api/admin/media/sweep": {path: "/api/admin/media/sweep", body: nothing},
		"GET /api/admin/status":       {path: "/api/admin/status"},
		"GET /api/admin/storage":      {path: "/api/admin/storage"},
		"GET /api/about":              {path: "/api/about"},
	}
}

// expect is what the table says an actor gets from a route, for the
// samples above.
func expect(rt *route, a actor) (status int, code string) {
	a = a.like()
	switch {
	case a == actNoSecret:
		return http.StatusForbidden, ""
	case rt.role == "":
		return http.StatusOK, ""
	case a == actAnonymous:
		return http.StatusUnauthorized, CodeNotSignedIn
	case !a.role().AtLeast(rt.role):
		return http.StatusForbidden, CodeForbidden
	case rt.stepUp && a != actAdminStepUp:
		return http.StatusForbidden, CodeStepUpRequired
	}
	if rt.rule != nil && rt.rule.name == "own-person" {
		// The sample addresses somebody who came with the import.
		switch a {
		case actEditor:
			return http.StatusForbidden, CodeNotYours
		case actAdmin:
			return http.StatusForbidden, CodeStepUpRequired
		}
	}
	return http.StatusOK, ""
}

func (w *world) send(rt *route, sm sample, a actor, opts ...reqOpt) *reply {
	w.e.t.Helper()
	c := w.clients[a]
	if a == actNoSecret {
		opts = append(opts, noSecret)
	}
	opts = append(append([]reqOpt(nil), sm.opts...), opts...)
	if sm.body == nil {
		return c.call(rt.method, sm.path, nil, opts...)
	}
	return c.call(rt.method, sm.path, sm.body(), opts...)
}

func TestAuthMatrix(t *testing.T) {
	routes := newAPIEnv(t, envOptions{}).srv.table
	cells := 0
	for i := range routes {
		rt := &routes[i]
		t.Run(rt.pattern(), func(t *testing.T) {
			t.Parallel()
			var refused, allowed []actor
			for _, a := range actors {
				if status, _ := expect(rt, a); status == http.StatusOK {
					allowed = append(allowed, a)
				} else {
					refused = append(refused, a)
				}
			}

			// Everybody who is turned away, on one site, which must be
			// exactly as it was afterwards.
			w := newWorld(t, false)
			sm, ok := w.samples()[rt.pattern()]
			if !ok {
				t.Fatalf("no sample request for %s", rt.pattern())
			}
			if sm.emptyTree {
				w = newWorld(t, true)
				sm = w.samples()[rt.pattern()]
			}
			before := w.snapshot()
			for _, a := range refused {
				status, code := expect(rt, a)
				r := w.send(rt, sm, a)
				if a == actNoSecret {
					if r.status != status || r.raw != "forbidden\n" || !strings.HasPrefix(r.header.Get("Content-Type"), "text/plain") {
						t.Errorf("%s: %d %q, want a bare 403", a, r.status, r.raw)
					}
					continue
				}
				if got, _ := r.errCode(); r.status != status || got != code {
					t.Errorf("%s: %d %s, want %d %s", a, r.status, strings.TrimSpace(r.raw), status, code)
				}
				if r.setCookie != nil && status == http.StatusUnauthorized {
					t.Errorf("%s: a 401 set a session cookie", a)
				}
			}
			if after := w.snapshot(); after != before {
				t.Errorf("refused requests changed the site:\nbefore %s\nafter  %s", before, after)
			}

			// Everybody who is let in, each on a site of their own.
			for _, a := range allowed {
				w := newWorld(t, sm.emptyTree)
				sm := w.samples()[rt.pattern()]
				if sm.prepare != nil {
					sm.prepare(w.clients[a])
				}
				if r := w.send(rt, sm, a); r.status != http.StatusOK {
					t.Errorf("%s: %d %s, want 200", a, r.status, strings.TrimSpace(r.raw))
				}
			}
		})
		cells += len(actors)
	}
	if want := len(wantTable) * len(actors); cells != want {
		t.Errorf("the matrix has %d cells, want %d", cells, want)
	}
}

// Cookies prove nothing here (every site under the same registrable domain
// is "same-site"), so every
// route that changes something must turn away a request that does not come
// from the application's own page, whoever is signed in.
func TestEveryMutatingRouteRefusesForeignRequests(t *testing.T) {
	w := newWorld(t, false)
	samples := w.samples()
	variants := []struct {
		name   string
		opts   []reqOpt
		status int
		code   string
	}{
		{"a sibling site, as the browser reports it", []reqOpt{header("Origin", "https://evil.example.org"), header("Sec-Fetch-Site", "same-site")}, 403, CodeCrossOrigin},
		{"another site", []reqOpt{header("Origin", "https://other.example.net"), header("Sec-Fetch-Site", "cross-site")}, 403, CodeCrossOrigin},
		{"a sibling site, from a browser without Sec-Fetch-Site", []reqOpt{header("Origin", "https://evil.example.org"), without("Sec-Fetch-Site")}, 403, CodeCrossOrigin},
		{"this name over plain http", []reqOpt{header("Origin", "http://"+testHost), without("Sec-Fetch-Site")}, 403, CodeCrossOrigin},
		{"this name over plain http, claimed same-origin", []reqOpt{header("Origin", "http://"+testHost)}, 403, CodeCrossOrigin},
		{"without the application's header", []reqOpt{without(RequestHeader)}, 403, CodeRequestHeader},
		{"the application's header with another value", []reqOpt{header(RequestHeader, "true")}, 403, CodeRequestHeader},
		{"a form's content type", []reqOpt{header("Content-Type", "text/plain")}, 415, CodeUnsupportedMediaType},
		{"a content type with a parameter", []reqOpt{header("Content-Type", "application/json; charset=utf-8")}, 415, CodeUnsupportedMediaType},
		{"no content type", []reqOpt{without("Content-Type")}, 415, CodeUnsupportedMediaType},
		{"a sibling site, without Origin", []reqOpt{header("Sec-Fetch-Site", "same-site"), without("Origin")}, 403, CodeCrossOrigin},
		{"another site claiming this origin", []reqOpt{header("Sec-Fetch-Site", "cross-site")}, 403, CodeCrossOrigin},
		{"an opaque origin", []reqOpt{header("Origin", "null"), without("Sec-Fetch-Site")}, 403, CodeCrossOrigin},
		{"the English alias name as origin", []reqOpt{header("Origin", "https://family.example.org")}, 403, CodeCrossOrigin},
		{"this name with a port", []reqOpt{header("Origin", "https://"+testHost+":443")}, 403, CodeCrossOrigin},
		{"Sec-Fetch-Site twice", []reqOpt{headers("Sec-Fetch-Site", "same-origin")}, 403, CodeCrossOrigin},
		{"Origin twice", []reqOpt{headers("Origin", "https://evil.example.org")}, 403, CodeCrossOrigin},
		{"a typed address on another site", []reqOpt{header("Sec-Fetch-Site", "none"), header("Origin", "https://evil.example.org")}, 403, CodeCrossOrigin},
		{"a form's urlencoded content type", []reqOpt{header("Content-Type", "application/x-www-form-urlencoded")}, 415, CodeUnsupportedMediaType},
		{"a form's multipart content type", []reqOpt{header("Content-Type", "multipart/form-data; boundary=x")}, 415, CodeUnsupportedMediaType},
		{"two content types", []reqOpt{headers("Content-Type", "application/json")}, 415, CodeUnsupportedMediaType},
	}
	before := w.snapshot()
	n := 0
	for i := range w.e.srv.table {
		rt := &w.e.srv.table[i]
		if rt.method == http.MethodGet {
			continue
		}
		n++
		sm, ok := samples[rt.pattern()]
		if !ok {
			t.Fatalf("no sample request for %s", rt.pattern())
		}
		for _, a := range []actor{actAdminStepUp, actAnonymous} {
			for _, v := range variants {
				r := w.send(rt, sm, a, v.opts...)
				if got, _ := r.errCode(); r.status != v.status || got != v.code {
					t.Errorf("%s as %s, %s: %d %s, want %d %s", rt.pattern(), a, v.name, r.status, strings.TrimSpace(r.raw), v.status, v.code)
				}
				if r.setCookie != nil {
					t.Errorf("%s as %s, %s: the refusal set a cookie", rt.pattern(), a, v.name)
				}
			}
		}
	}
	if n < 20 {
		t.Fatalf("only %d mutating routes were tried", n)
	}
	if after := w.snapshot(); after != before {
		t.Errorf("refused requests changed the site:\nbefore %s\nafter  %s", before, after)
	}
	// The attempts are in the audit log, by route pattern, and the flood
	// was not written out line by line.
	var lines, suppressed int
	for _, en := range w.e.audit() {
		if en.Event != auditEventCSRF {
			continue
		}
		lines++
		if en.Outcome != auth.OutcomeRefused || en.Actor != "" || !strings.HasPrefix(en.Detail[auditDetailRoute], "POST /api/") ||
			strings.Contains(en.Detail[auditDetailRoute], w.target) {
			t.Errorf("audit entry of a foreign request: %+v", en)
		}
		if en.Detail[auditDetailSuppress] != "" {
			suppressed++
		}
	}
	if lines == 0 || lines > refusalAuditBurst {
		t.Errorf("%d audit entries for %d foreign requests, want 1..%d", lines, n*len(variants)*2, refusalAuditBurst)
	}
	// Ten minutes later the next one is written, and says how many were
	// not.
	w.e.clock.Add(csrfAuditEvery)
	w.send(&route{method: http.MethodPost}, samples["POST /api/me"], actAdminStepUp, without(RequestHeader)).refused(403, CodeRequestHeader)
	found := false
	for _, en := range w.e.audit() {
		if en.Event == auditEventCSRF && en.Detail[auditDetailSuppress] != "" {
			found = true
			if en.Detail[auditDetailSuppress] == "0" {
				t.Errorf("suppressed count: %+v", en)
			}
		}
	}
	if !found {
		t.Errorf("no audit entry reports the foreign requests that were left out (suppressed before: %d)", suppressed)
	}
}

// The 256 kB cap holds on every route that takes a body.
func TestEveryJSONRouteCapsItsBody(t *testing.T) {
	w := newWorld(t, false)
	samples := w.samples()
	big := `{"filler":"` + strings.Repeat("a", MaxJSONBody) + `"}`
	before := w.snapshot()
	for i := range w.e.srv.table {
		rt := &w.e.srv.table[i]
		if rt.method == http.MethodGet || len(rt.bodyTypes) > 0 {
			continue // (the upload's own cap: TestUploadRefusals)
		}
		a := actAdminStepUp
		if rt.role == "" {
			a = actAnonymous
		}
		sm := samples[rt.pattern()]
		c := w.clients[a]
		// (Half a minute between routes: the requests below count against
		// the account's edit budget, which must not be what answers.)
		w.e.clock.Add(30 * time.Second)
		c.call(rt.method, sm.path, big).refused(http.StatusRequestEntityTooLarge, CodeBodyTooLarge)
		// The same without a Content-Length to go by.
		c.call(rt.method, sm.path, big, func(r *http.Request) { r.ContentLength = -1 }).
			refused(http.StatusRequestEntityTooLarge, CodeBodyTooLarge)
		// And what is not one JSON object of the route's fields is a 400.
		for _, bad := range []string{``, `[]`, `"x"`, `{"noSuchField":1}`, `{} {}`, `{"a":"\ud800"}`} {
			r := c.call(rt.method, sm.path, bad)
			if code, _ := r.errCode(); r.status != http.StatusBadRequest || (code != CodeInvalidJSON && code != CodeInvalidUTF8) {
				t.Errorf("%s with body %q: %d %s, want 400 invalid-json", rt.pattern(), bad, r.status, strings.TrimSpace(r.raw))
			}
		}
	}
	if after := w.snapshot(); after != before {
		t.Errorf("refused bodies changed the site:\nbefore %s\nafter  %s", before, after)
	}
}

// Unknown paths and wrong methods under /api are JSON 404s for everybody
// and never the single-page app.
func TestUnknownAPIPathsStay404(t *testing.T) {
	w := newWorld(t, false)
	for _, a := range []actor{actAnonymous, actViewer, actAdminStepUp} {
		c := w.clients[a]
		for _, target := range []string{
			"/api/", "/api/nothing", "/api/tree/", "/api/tree/x", "/api/people", "/api/people/", "/api/people/" + homePerson + "/photos/x",
			"/api/media", "/api/media/", "/api/media/" + strings.Repeat("a", 64) + "/x", "/api/media/upload/x",
			"/api/admin", "/api/admin/", "/api/admin/accounts/" + w.target + "/devices", "/api/me/x", "/api/join/x",
		} {
			c.get(target).refused(http.StatusNotFound, CodeNotFound)
			c.post(target, nil).refused(http.StatusNotFound, CodeNotFound)
		}
		// A route's path with a method it does not have.
		c.get("/api/join").refused(http.StatusNotFound, CodeNotFound)
		c.get("/api/signout").refused(http.StatusNotFound, CodeNotFound)
		c.post("/api/tree", nil).refused(http.StatusNotFound, CodeNotFound)
		c.post("/api/public", nil).refused(http.StatusNotFound, CodeNotFound)
		for _, m := range []string{http.MethodPut, http.MethodPatch, http.MethodDelete} {
			c.call(m, "/api/me", "{}").refused(http.StatusNotFound, CodeNotFound)
			c.call(m, "/api/people/"+homePerson, "{}").refused(http.StatusNotFound, CodeNotFound)
		}
	}
}
