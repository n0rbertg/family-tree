package auth

import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"familytree/internal/store"
	"familytree/internal/tree"
)

// The tree service answers the delete rule's question as it is.
var _ Creators = (*tree.Service)(nil)

func TestBootstrap(t *testing.T) {
	e := newEnv(t)
	if e.svc.Initialised() {
		t.Fatal("a new data folder is initialised")
	}
	if st := e.svc.Status(); st.Initialised || st.Accounts != 0 || st.Unavailable != "" || len(st.Damaged) != 0 {
		t.Fatalf("status of a new data folder: %+v", st)
	}
	if got := e.svc.Accounts(); len(got) != 0 {
		t.Fatalf("accounts: %+v", got)
	}

	// The role in the input is ignored: the first account is an administrator.
	acc, inv, err := e.svc.Bootstrap(NewAccount{Name: "  Teszt   Elek ", Role: RoleViewer, Lang: LangEN, TextSize: TextLarge})
	if err != nil {
		t.Fatal(err)
	}
	if !accountIDRE.MatchString(acc.ID) || acc.Name != "Teszt Elek" || acc.Role != RoleAdmin || acc.Lang != LangEN ||
		acc.TextSize != TextLarge || acc.CreatedBy != "cli" || !acc.Created.Equal(t0) || acc.Disabled {
		t.Fatalf("first account: %+v", acc)
	}
	if !validToken(inv.Token) || inv.State != InviteUnused || inv.Account != acc.ID {
		t.Fatalf("first invite: %+v", inv.InviteInfo)
	}
	if !e.svc.Initialised() {
		t.Fatal("not initialised after Bootstrap")
	}
	if a := e.lastAudit(EventBootstrap); a.Actor != "cli" || a.Target != acc.ID || a.Outcome != OutcomeOK || !a.Time.Equal(t0) {
		t.Fatalf("audit: %+v", a)
	}

	// Only once.
	_, _, err = e.svc.Bootstrap(NewAccount{Name: "Példa Panna"})
	wantErr(t, err, ErrInitialised)
	_, _, err = e.svc.Bootstrap(NewAccount{Name: ""})
	wantErr(t, err, ErrInvalid)

	// The whole way in: invite, sign in, set the password, add a relative.
	cookie := e.signIn(inv.Token, uaWindows)
	id := e.auth(cookie)
	if id.StepUp() || id.HasPassword {
		t.Fatalf("a new administrator: %+v", id)
	}
	_, _, err = e.svc.CreateAccount(id.Actor(), NewAccount{Name: "Minta Mária"})
	wantErr(t, err, ErrStepUpRequired)
	id, err = e.svc.SetPassword(ctx, cookie, "", testPassword)
	if err != nil {
		t.Fatal(err)
	}
	maria, minv, err := e.svc.CreateAccount(id.Actor(), NewAccount{Name: "Minta Mária", PersonUID: "00000000-0000-4000-8000-000000000001"})
	if err != nil {
		t.Fatal(err)
	}
	if maria.Role != RoleEditor || maria.Lang != LangHU || maria.TextSize != TextNormal || maria.CreatedBy != acc.ID ||
		maria.PersonUID != "00000000-0000-4000-8000-000000000001" || maria.ID == acc.ID {
		t.Fatalf("invited relative: %+v", maria)
	}
	if minv.CreatedBy != acc.ID || JoinLink("https://csaladfa.example.org", minv.Token) != "https://csaladfa.example.org/join#"+minv.Token {
		t.Fatalf("invite: %+v", minv.InviteInfo)
	}

	// Everything is there again after a restart.
	e.reopen()
	list := e.svc.Accounts()
	if len(list) != 2 || list[0].ID != acc.ID || list[1].ID != maria.ID || list[0].State != StateSignedIn || list[1].State != StateNeverOpened {
		t.Fatalf("accounts after a restart: %+v", list)
	}
	got, ok := e.svc.Account(maria.ID)
	if !ok || !got.Created.Equal(maria.Created) {
		t.Fatalf("Account = %+v, %v; want %+v", got, ok, maria)
	}
	got.Created = maria.Created
	if got != maria {
		t.Fatalf("Account = %+v; want %+v", got, maria)
	}
	e.signIn(minv.Token, uaPixel)
}

func TestAccountInputIsChecked(t *testing.T) {
	e := newEnv(t)
	bad := map[string]NewAccount{
		"name":      {Name: "   "},
		"name ":     {Name: strings.Repeat("ő", MaxNameLen+1)},
		"name  ":    {Name: "Minta‮airáM"}, // a right-to-left override
		"name   ":   {Name: "Minta\x00Mária"},
		"name    ":  {Name: "Minta \xff"},
		"role":      {Name: "Minta Mária", Role: "owner"},
		"lang":      {Name: "Minta Mária", Lang: "de"},
		"textSize":  {Name: "Minta Mária", TextSize: "huge"},
		"personUid": {Name: "Minta Mária", PersonUID: "has a blank"},
	}
	for field, in := range bad {
		_, _, err := e.svc.CreateAccount(CLI(), in)
		var ie *InvalidError
		if !errors.As(err, &ie) || ie.Field != strings.TrimSpace(field) || !errors.Is(err, ErrInvalid) {
			t.Errorf("%+v: error %v; want invalid %s", in, err, strings.TrimSpace(field))
		}
	}
	if e.svc.Initialised() {
		t.Fatal("a refused account was created")
	}
	// A name of exactly the longest length, with Hungarian letters, in
	// decomposed form: stored composed.
	long := strings.Repeat("ő", MaxNameLen)
	acc, _, err := e.svc.CreateAccount(CLI(), NewAccount{Name: long, Role: RoleAdmin})
	if err != nil || acc.Name != strings.Repeat("ő", MaxNameLen) {
		t.Fatalf("longest name: %q, %v", acc.Name, err)
	}

	maria, _ := e.join("Minta Mária", "", uaPixel)
	name, lang, size, uid := "Minta Máriáné", LangEN, TextLarge, "UID-1"
	got, err := e.svc.UpdateAccount(CLI(), maria.acc.ID, AccountPatch{Name: &name, Lang: &lang, TextSize: &size, PersonUID: &uid})
	if err != nil || got.Name != name || got.Lang != lang || got.TextSize != size || got.PersonUID != uid {
		t.Fatalf("UpdateAccount = %+v, %v", got, err)
	}
	// The log says which fields changed, not what they are now.
	a := e.lastAudit(EventAccountUpdate)
	if a.Detail["fields"] != "name,lang,textSize,personUid" || a.Actor != "cli" {
		t.Fatalf("audit: %+v", a)
	}
	// Nothing changed: nothing written, nothing logged.
	before := e.stateBytes()
	if _, err := e.svc.UpdateAccount(CLI(), maria.acc.ID, AccountPatch{Name: &name}); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, e.stateBytes()) || len(e.audit(AuditQuery{Event: EventAccountUpdate})) != 1 {
		t.Fatal("an update that changes nothing was written or logged")
	}
	empty := ""
	_, err = e.svc.UpdateAccount(CLI(), maria.acc.ID, AccountPatch{Name: &empty})
	wantErr(t, err, ErrInvalid)
	_, err = e.svc.UpdateAccount(CLI(), "a0000000000", AccountPatch{Name: &name})
	wantErr(t, err, ErrNotFound)
	// The link to a person can be removed.
	if got, err := e.svc.UpdateAccount(CLI(), maria.acc.ID, AccountPatch{PersonUID: &empty}); err != nil || got.PersonUID != "" {
		t.Fatalf("removing the link: %+v, %v", got, err)
	}

	// Members change their own language and text size, nothing else and
	// nobody else's.
	hu := LangHU
	got, err = e.svc.SetPreferences(maria.actor(), Preferences{Lang: &hu})
	if err != nil || got.Lang != LangHU || got.TextSize != TextLarge {
		t.Fatalf("SetPreferences = %+v, %v", got, err)
	}
	if id := e.auth(maria.cookie); id.Account.Lang != LangHU {
		t.Fatalf("identity after SetPreferences: %+v", id.Account)
	}
	xx := "xx"
	_, err = e.svc.SetPreferences(maria.actor(), Preferences{TextSize: &xx})
	wantErr(t, err, ErrInvalid)
	_, err = e.svc.SetPreferences(CLI(), Preferences{Lang: &hu})
	wantErr(t, err, ErrNoSession)
	_, err = e.svc.SetPreferences(Actor{}, Preferences{Lang: &hu})
	wantErr(t, err, ErrNoSession)
}

func TestAdminActionsAreCheckedInsideTheService(t *testing.T) {
	e := newEnv(t)
	admin := e.admin()
	maria, _ := e.join("Minta Mária", "", uaPixel)
	peter, _ := e.join("Próba Péter", RoleViewer, uaPixel)
	panna, _ := e.join("Példa Panna", RoleAdmin, uaIPhone)
	name := "Valaki Vilma"

	actions := map[string]func(by Actor) error{
		"CreateAccount": func(by Actor) error { _, _, err := e.svc.CreateAccount(by, NewAccount{Name: name}); return err },
		"UpdateAccount": func(by Actor) error {
			_, err := e.svc.UpdateAccount(by, peter.acc.ID, AccountPatch{Name: &name})
			return err
		},
		"SetRole":         func(by Actor) error { _, err := e.svc.SetRole(by, peter.acc.ID, RoleEditor); return err },
		"SetDisabled":     func(by Actor) error { _, err := e.svc.SetDisabled(by, peter.acc.ID, true); return err },
		"NewInvite":       func(by Actor) error { _, err := e.svc.NewInvite(by, peter.acc.ID); return err },
		"EndInvite":       func(by Actor) error { _, err := e.svc.EndInvite(by, peter.acc.ID); return err },
		"EndSession":      func(by Actor) error { return e.svc.EndSession(by, peter.acc.ID, peter.id.Device.ID) },
		"EndAllSessions":  func(by Actor) error { _, err := e.svc.EndAllSessions(by, peter.acc.ID, ""); return err },
		"ResetPassword":   func(by Actor) error { _, err := e.svc.ResetPassword(by, panna.acc.ID); return err },
		"SetContact":      func(by Actor) error { return e.svc.SetContact(by, Contact{Name: name, Phone: "+36 30 123 4567"}) },
		"MarkNoticesRead": func(by Actor) error { _, err := e.svc.MarkNoticesRead(by); return err },
	}
	e.clock.Add(StepUpWindow) // the administrator's window has shut
	locked := e.auth(admin.cookie)
	before := e.stateBytes()
	unread := e.svc.UnreadNotices()
	forged := Actor{account: admin.acc.ID, session: maria.id.Device.ID} // somebody else's device
	for what, do := range actions {
		wantErr(t, do(Actor{}), ErrNoSession)
		wantErr(t, do(forged), ErrNoSession)
		wantErr(t, do(maria.actor()), ErrForbidden)
		if err := do(locked.Actor()); !errors.Is(err, ErrStepUpRequired) {
			t.Errorf("%s by an administrator without the admin window: %v", what, err)
		}
	}
	if !bytes.Equal(before, e.stateBytes()) || e.svc.UnreadNotices() != unread || !e.svc.Contact().IsZero() {
		t.Fatal("a refused action changed something")
	}
	e.auth(peter.cookie)

	// With the window open, and from the command line, they all work.
	e.stepUp(&admin)
	for _, what := range []string{"CreateAccount", "UpdateAccount", "SetRole", "NewInvite", "EndInvite", "ResetPassword",
		"SetContact", "MarkNoticesRead", "EndSession", "EndAllSessions", "SetDisabled"} {
		if err := actions[what](admin.actor()); err != nil {
			t.Errorf("%s by an administrator with the admin window: %v", what, err)
		}
	}
	if _, err := e.svc.SetDisabled(CLI(), peter.acc.ID, false); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.NewInvite(CLI(), peter.acc.ID); err != nil {
		t.Fatal(err)
	}
}

// --- what is on disk ------------------------------------------------------------------

func TestNoTokenAndNoNameWhereItDoesNotBelong(t *testing.T) {
	e := newEnv(t)
	var secrets []string
	keep := func(s string) string { secrets = append(secrets, s); return s }

	acc, inv, err := e.svc.Bootstrap(NewAccount{Name: "Teszt Elek"})
	if err != nil {
		t.Fatal(err)
	}
	admin := member{acc: acc, cookie: keep(e.signIn(keep(inv.Token), uaWindows))}
	if admin.id, err = e.svc.SetPassword(ctx, admin.cookie, "", keep(testPassword)); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.SetContact(admin.actor(), Contact{Name: "Teszt Elek", Phone: "+36 30 123 4567"}); err != nil {
		t.Fatal(err)
	}
	maria, minv, err := e.svc.CreateAccount(admin.actor(), NewAccount{Name: "Minta Mária"})
	if err != nil {
		t.Fatal(err)
	}
	keep(minv.Token)
	c1 := keep(e.signIn(minv.Token, uaPixel))
	c2 := keep(e.signIn(minv.Token, uaIPhone))
	// A role change, so that replacement cookies exist in every stage.
	if _, err := e.svc.SetRole(admin.actor(), maria.ID, RoleViewer); err != nil {
		t.Fatal(err)
	}
	n1 := keep(e.auth(c1).Token) // offered, pending
	n2 := keep(e.auth(c2).Token)
	e.auth(n2) // taken over; c2 is the previous value now
	// Refusals of every kind, a wrong password, a second invite, ended.
	other, _ := e.svc.newToken()
	e.redeem(keep(other), uaPixel, "")
	old, err := e.svc.NewInvite(admin.actor(), maria.ID)
	if err != nil {
		t.Fatal(err)
	}
	keep(old.Token)
	if _, err := e.svc.EndInvite(admin.actor(), maria.ID); err != nil {
		t.Fatal(err)
	}
	e.redeem(old.Token, uaPixel, "")
	e.redeem(minv.Token, uaPixel, "")
	_, _ = e.svc.StepUp(ctx, admin.cookie, keep(wrongPassword))
	if err := e.svc.SignOut(n2); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.SetDisabled(admin.actor(), maria.ID, true); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Audit(admin.actor(), "tree-export", OutcomeOK, "", map[string]string{"format": "zip"}); err != nil {
		t.Fatal(err)
	}
	e.reopen()
	_ = n1

	files := e.allFiles()
	for _, name := range []string{"state/auth.json", "state/notices.json", "state/settings.json", "logs/audit.jsonl", "logs/refused.jsonl"} {
		if len(files[name]) == 0 {
			t.Fatalf("%s is missing or empty; files: %v", name, len(files))
		}
	}
	for name, content := range files {
		for _, secret := range secrets {
			if len(secret) < 20 {
				t.Fatalf("a secret is suspiciously short: %q", secret)
			}
			if bytes.Contains(content, []byte(secret)) {
				t.Errorf("%s contains a token, cookie value or password in clear", name)
			}
		}
		info, err := os.Stat(filepath.Join(e.dir, name))
		if err != nil || info.Mode().Perm() != 0o600 {
			t.Errorf("%s: mode %v, %v; want 0600", name, info.Mode().Perm(), err)
		}
	}
	// What is stored instead: hashes.
	state := files["state/auth.json"]
	for _, h := range []string{hashToken(kindSession, admin.cookie), hashToken(kindInvite, inv.Token), hashToken(kindInvite, old.Token)} {
		if !bytes.Contains(state, []byte(h)) {
			t.Error("a hash that should be in the state file is not")
		}
	}
	// Names are in the accounts and the settings, and nowhere else: not
	// in the audit log, not in the notices.
	for _, name := range []string{"logs/audit.jsonl", "logs/refused.jsonl", "state/notices.json"} {
		for _, word := range []string{"Teszt", "Elek", "Minta", "Mária", "+36", "30 123"} {
			if bytes.Contains(files[name], []byte(word)) {
				t.Errorf("%s contains %q: names and phone numbers do not belong there", name, word)
			}
		}
	}
	// Every line of the audit log is one JSON object with who, what, when
	// and how it ended. What nobody signed in caused is in a file of its
	// own; the two share one run of numbers, with no number missing.
	events := map[string]bool{}
	seen := map[int64]bool{}
	for _, name := range []string{"logs/audit.jsonl", "logs/refused.jsonl"} {
		last := int64(0)
		for i, line := range bytes.Split(bytes.TrimSpace(files[name]), []byte("\n")) {
			var a AuditEntry
			if err := json.Unmarshal(line, &a); err != nil {
				t.Fatalf("%s line %d: %v", name, i+1, err)
			}
			if a.Seq <= last || seen[a.Seq] || a.Time.IsZero() || a.Event == "" || a.Outcome == "" {
				t.Fatalf("%s line %d: %+v", name, i+1, a)
			}
			if (a.Actor == "") != (name == "logs/refused.jsonl") {
				t.Fatalf("%s line %d is in the wrong file: %+v", name, i+1, a)
			}
			last, seen[a.Seq] = a.Seq, true
			events[a.Event+" "+a.Outcome] = true
		}
	}
	for n := int64(1); n <= int64(len(seen)); n++ {
		if !seen[n] {
			t.Fatalf("no audit entry number %d of %d", n, len(seen))
		}
	}
	for _, want := range []string{
		"bootstrap ok", "sign-in ok", "password-set ok", "contact-set ok", "account-create ok", "invite-create ok",
		"role-change ok", "join refused", "invite-end ok", "step-up failed", "sign-out ok", "account-disable ok",
		"tree-export ok",
	} {
		if !events[want] {
			t.Errorf("no audit entry %q; have %v", want, events)
		}
	}
}

// --- damaged and missing state ----------------------------------------------------------

// plant writes a file into the data folder behind the service's back; the
// service must be closed.
func (e *env) plant(name, content string) {
	e.t.Helper()
	path := filepath.Join(e.dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		e.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		e.t.Fatal(err)
	}
}

func TestDamagedStateFileIsSetAside(t *testing.T) {
	for name, content := range map[string]string{
		"garbage":       "\x00\x01 not json at all",
		"cut short":     `{"version": 1, "accounts": [{"id": "a00000`,
		"wrong shape":   `["a", "list"]`,
		"wrong types":   `{"version": 1, "accounts": {"id": 7}}`,
		"two documents": `{"version": 1}{"version": 1}`,
		"empty":         "",
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			admin := e.admin()
			e.close()
			e.plant("state/auth.json", content)
			e.open() // must not fail

			st := e.svc.Status()
			if st.Initialised || st.Unavailable != "" || len(st.Damaged) != 1 {
				t.Fatalf("status: %+v", st)
			}
			if st.Damaged[0] != "state/damaged-20261213T090000Z-auth.json" {
				t.Fatalf("set aside as %q", st.Damaged[0])
			}
			kept, err := os.ReadFile(filepath.Join(e.dir, st.Damaged[0]))
			if err != nil || string(kept) != content {
				t.Fatalf("the damaged file was not kept as it was: %q, %v", kept, err)
			}
			// Nobody is signed in, and the command line gets the
			// administrator back in. The new account has another id than
			// the lost one, so it inherits nothing in the tree's journal.
			e.noSession(admin.cookie)
			if err := e.svc.Health(); err != nil {
				t.Fatal(err)
			}
			acc, inv, err := e.svc.Bootstrap(NewAccount{Name: "Teszt Elek"})
			if err != nil || acc.ID == admin.acc.ID {
				t.Fatalf("Bootstrap after the damage: %+v, %v", acc, err)
			}
			e.signIn(inv.Token, uaWindows)

			// The next start is a normal one; a second damaged file gets
			// a name of its own.
			e.close()
			e.open()
			if st := e.svc.Status(); !st.Initialised || len(st.Damaged) != 0 {
				t.Fatalf("status after the next start: %+v", st)
			}
			e.close()
			e.plant("state/auth.json", "{")
			e.open()
			if st := e.svc.Status(); len(st.Damaged) != 1 || st.Damaged[0] != "state/damaged-20261213T090000Z-1-auth.json" {
				t.Fatalf("second damaged file: %+v", st.Damaged)
			}
		})
	}
}

func TestEntriesThatMakeNoSenseAreDropped(t *testing.T) {
	e := newEnv(t)
	admin := e.admin()
	maria, inv := e.join("Minta Mária", "", uaPixel)
	e.close()

	var f map[string][]map[string]any
	raw, err := os.ReadFile(filepath.Join(e.dir, "state", "auth.json"))
	if err != nil {
		t.Fatal(err)
	}
	var whole map[string]json.RawMessage
	if err := json.Unmarshal(raw, &whole); err != nil {
		t.Fatal(err)
	}
	f = map[string][]map[string]any{}
	for _, key := range []string{"accounts", "invites", "sessions"} {
		var list []map[string]any
		if err := json.Unmarshal(whole[key], &list); err != nil {
			t.Fatal(err)
		}
		f[key] = list
	}
	clone := func(m map[string]any, changes map[string]any) map[string]any {
		out := map[string]any{}
		for k, v := range m {
			out[k] = v
		}
		for k, v := range changes {
			out[k] = v
		}
		return out
	}
	hash := strings.Repeat("ab", 32)
	sess := f["sessions"][1] // Mária's
	f["accounts"] = append(f["accounts"],
		clone(f["accounts"][1], nil),                                                  // the same id twice
		clone(f["accounts"][1], map[string]any{"id": "../../etc"}),                    // not an id
		clone(f["accounts"][1], map[string]any{"id": "a1111111111", "role": "owner"}), // unknown role: kept, as a viewer
	)
	f["sessions"] = append(f["sessions"],
		clone(sess, map[string]any{"id": "d111111111111", "hash": hash, "account": "a9999999999"}), // nobody's
		clone(sess, map[string]any{"id": "d222222222222", "hash": "tooshort"}),
		clone(sess, map[string]any{"id": "d333333333333"}),            // a hash twice
		clone(sess, map[string]any{"hash": strings.Repeat("cd", 32)}), // an id twice
		clone(sess, map[string]any{"id": "d444444444444", "hash": strings.Repeat("ef", 32), "created": "0001-01-01T00:00:00Z"}),
	)
	f["invites"] = append(f["invites"],
		clone(f["invites"][0], map[string]any{"id": "i111111111111", "hash": strings.Repeat("12", 32), "account": "a9999999999"}),
		clone(f["invites"][0], map[string]any{"id": "nope"}),
	)
	out, err := json.Marshal(map[string]any{"version": 1, "accounts": f["accounts"], "invites": f["invites"], "sessions": f["sessions"], "future": true})
	if err != nil {
		t.Fatal(err)
	}
	e.plant("state/auth.json", string(out))
	e.open()

	st := e.svc.Status()
	if st.Dropped != 10 || st.Unavailable != "" || len(st.Damaged) != 0 || st.Accounts != 3 || st.Devices != 2 || st.Admins != 1 {
		t.Fatalf("status: %+v", st)
	}
	// What was sound still works.
	e.auth(admin.cookie)
	e.auth(maria.cookie)
	e.signIn(inv.Token, uaWindows)
	if acc, ok := e.svc.Account("a1111111111"); !ok || acc.Role != RoleViewer {
		t.Fatalf("the account with an unknown role: %+v, %v", acc, ok)
	}
}

func TestStateThatCannotBeUsedIsLeftAlone(t *testing.T) {
	newer := `{"version": 2, "accounts": [], "somethingNew": {"a": 1}}`
	for name, prepare := range map[string]func(e *env){
		"written by a newer version": func(e *env) { e.plant("state/auth.json", newer) },
		"not a file": func(e *env) {
			path := filepath.Join(e.dir, "state", "auth.json")
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(path, 0o700); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			admin := e.admin()
			e.close()
			prepare(e)
			e.open() // must not fail

			st := e.svc.Status()
			if st.Unavailable == "" || len(st.Damaged) != 0 {
				t.Fatalf("status: %+v", st)
			}
			wantErr(t, e.svc.Health(), ErrUnavailable)
			_, err := e.svc.Authenticate(admin.cookie)
			wantErr(t, err, ErrUnavailable)
			_, _, err = e.svc.Bootstrap(NewAccount{Name: "Teszt Elek"})
			wantErr(t, err, ErrUnavailable)
			_, err = e.svc.Redeem(RedeemInput{Token: admin.cookie})
			wantErr(t, err, ErrUnavailable)
			_, err = e.svc.StepUp(ctx, admin.cookie, testPassword)
			wantErr(t, err, ErrUnavailable)
			wantErr(t, e.svc.Maintain(), ErrUnavailable)
			wantErr(t, e.svc.SignOut(admin.cookie), ErrUnavailable)

			// Nothing was written over it.
			info, err := os.Stat(filepath.Join(e.dir, "state", "auth.json"))
			if err != nil {
				t.Fatal(err)
			}
			if !info.IsDir() {
				if got, _ := os.ReadFile(filepath.Join(e.dir, "state", "auth.json")); string(got) != newer {
					t.Fatalf("the file was changed: %s", got)
				}
			}
		})
	}
}

func TestDamagedNoticesSettingsAndAuditLog(t *testing.T) {
	e := newEnv(t)
	admin := e.admin()
	if err := e.svc.SetContact(admin.actor(), Contact{Name: "Teszt Elek", Phone: "06 30 123 4567"}); err != nil {
		t.Fatal(err)
	}
	seqBefore := e.lastAudit(EventContactSet).Seq
	e.close()
	e.plant("state/notices.json", `{"version": 1, "notices": [{"id": `)
	e.plant("state/settings.json", `not json`)
	raw, err := os.ReadFile(filepath.Join(e.dir, "logs", "audit.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	e.plant("logs/audit.jsonl", string(raw)+"this line is not JSON\n{\"seq\": \"x\"}\n{\"seq\": 7, \"event\": \"cut sho")
	e.open() // must not fail

	st := e.svc.Status()
	if len(st.Damaged) != 2 || st.Unavailable != "" || !st.Initialised {
		t.Fatalf("status: %+v", st)
	}
	// Accounts and sessions are not affected.
	e.auth(admin.cookie)
	if got := e.svc.Notices(0); len(got) != 0 {
		t.Fatalf("notices: %+v", got)
	}
	if !e.svc.Contact().IsZero() {
		t.Fatalf("contact: %+v", e.svc.Contact())
	}
	// All three carry on.
	phone := e.signInAgain(admin.acc.ID, uaPixel)
	if got := e.svc.Notices(0); len(got) != 1 || got[0].Kind != NoticeNewDevice || got[0].ID != 1 {
		t.Fatalf("notices after the damage: %+v", got)
	}
	if err := e.svc.SetContact(admin.actor(), Contact{Name: "Példa Panna", Phone: "+36 1 234 5678"}); err != nil {
		t.Fatal(err)
	}
	a := e.lastAudit(EventContactSet)
	if a.Seq <= seqBefore+1 {
		t.Fatalf("audit numbers after the damage: %d after %d", a.Seq, seqBefore)
	}
	all := e.audit(AuditQuery{Limit: 1000})
	for i := 1; i < len(all); i++ {
		if all[i].Seq >= all[i-1].Seq {
			t.Fatalf("audit numbers are not in order: %d before %d", all[i-1].Seq, all[i].Seq)
		}
	}
	e.reopen()
	e.auth(phone)
	if got := e.svc.Contact(); got.Name != "Példa Panna" {
		t.Fatalf("contact after a restart: %+v", got)
	}
	if got := e.svc.Notices(0); len(got) != 1 {
		t.Fatalf("notices after a restart: %+v", got)
	}
}

func TestMissingFoldersAndFilesAreAFreshStart(t *testing.T) {
	e := newEnv(t)
	admin := e.admin()
	e.close()
	for _, name := range []string{"state/auth.json", "state/notices.json", "state/settings.json", "logs/audit.jsonl"} {
		if err := os.Remove(filepath.Join(e.dir, filepath.FromSlash(name))); err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
	}
	e.open()
	st := e.svc.Status()
	if st.Initialised || st.Unavailable != "" || len(st.Damaged) != 0 || st.Dropped != 0 {
		t.Fatalf("status: %+v", st)
	}
	e.noSession(admin.cookie)
	if got := e.audit(AuditQuery{}); len(got) != 0 {
		t.Fatalf("audit log: %+v", got)
	}
	if _, _, err := e.svc.Bootstrap(NewAccount{Name: "Teszt Elek"}); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(nil, Options{}); err == nil {
		t.Fatal("Open without a store")
	}
}

func TestRandomSourceThatFailsGrantsNothing(t *testing.T) {
	e := newEnv(t)
	maria, inv := e.invite("Minta Mária", "")
	e.close()
	e.opt.Rand = failingReader{}
	e.open()
	_, err := e.svc.Redeem(RedeemInput{Token: inv.Token, UserAgent: uaPixel})
	if err == nil {
		t.Fatal("a sign-in without random numbers")
	}
	if _, _, err := e.svc.CreateAccount(CLI(), NewAccount{Name: "Próba Péter"}); err == nil {
		t.Fatal("an account without random numbers")
	}
	if _, err := e.svc.NewInvite(CLI(), maria.ID); err == nil {
		t.Fatal("an invite without random numbers")
	}
	if st := e.status(maria.ID); st.Invite.Uses != 0 || st.Devices != 0 || len(e.svc.Accounts()) != 1 {
		t.Fatalf("something was granted: %+v", st)
	}
}

type failingReader struct{}

func (failingReader) Read([]byte) (int, error) { return 0, errors.New("no entropy") }

func TestStoreErrorsAreTheStoreS(t *testing.T) {
	// The quota of state/ is an error of its own kind, and it too leaves
	// everything as it was.
	dir := t.TempDir()
	st, err := store.Open(dir, store.Options{MinFree: -1, Caps: map[string]int64{store.DirState: 2000}})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	quiet := slog.New(slog.DiscardHandler)
	svc, err := Open(st, Options{Argon2: cheapArgon, Now: func() time.Time { return t0 }, Logger: quiet})
	if err != nil {
		t.Fatal(err)
	}
	defer svc.Close()
	if _, _, err := svc.Bootstrap(NewAccount{Name: "Teszt Elek"}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 20; i++ {
		_, _, err = svc.CreateAccount(CLI(), NewAccount{Name: "Minta Mária"})
		if err != nil {
			break
		}
	}
	wantErr(t, err, store.ErrQuota)
	n := len(svc.Accounts())
	svc.Close()
	svc2, err := Open(st, Options{Logger: quiet})
	if err != nil {
		t.Fatal(err)
	}
	defer svc2.Close()
	if got := len(svc2.Accounts()); got != n {
		t.Fatalf("%d accounts on disk, %d in memory", got, n)
	}
}
