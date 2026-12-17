package httpd

import (
	"testing"
	"time"

	"familytree/internal/auth"
)

// The two fields the admin page's second half reads beside the rest
// (docs/API.md, "History and revert" and "The site's status"): the person a
// change added or edited, so that the history can say "hozzáadta: <name>",
// and when the server started, for the uptime.

func TestHistoryNamesThePersonOfTheChange(t *testing.T) {
	e := newAPIEnv(t, envOptions{fixture: "small"})
	admin := e.firstAdmin()
	editor := e.member(admin, "Nagy Réka", auth.RoleEditor, uaPixel)
	admin.post("/api/admin/stepup", map[string]string{"password": adminPassword}).ok()
	var added changeJSON
	editor.post("/api/people/"+homePerson+"/relatives", map[string]any{"rev": e.rev(), "relation": "child",
		"new": map[string]any{"given": "Bendegúz", "surname": "Kovács"}}).ok().into(&added)
	editor.post("/api/people/I27", map[string]any{"rev": e.rev(), "facts": map[string]any{"birthPlace": "Eger"}}).ok()

	var h historyJSON
	admin.get("/api/admin/history?limit=2").ok().into(&h)
	if len(h.Entries) != 2 {
		t.Fatalf("history: %+v", h.Entries)
	}
	if edit := h.Entries[0]; edit.Op != "edit-person" || edit.Person != "I27" {
		t.Errorf("the edit: %+v", edit)
	}
	if add := h.Entries[1]; add.Op != "add-child" || add.Person != added.Person || added.Person == "" || add.Family == "" {
		t.Errorf("the new child: %+v (change %+v)", add, added)
	}
}

func TestStatusSaysWhenTheServerStarted(t *testing.T) {
	e := newAPIEnv(t, envOptions{fixture: "small"})
	admin := e.firstAdmin()
	e.clock.Add(90 * time.Minute)
	var st statusJSON
	admin.get("/api/admin/status").ok().into(&st)
	if st.Started.IsZero() || st.Now.IsZero() {
		t.Fatalf("status without the times: %+v", st)
	}
	if up := st.Now.Sub(st.Started); up < 90*time.Minute {
		t.Errorf("uptime %v, started %v, now %v", up, st.Started, st.Now)
	}
}
