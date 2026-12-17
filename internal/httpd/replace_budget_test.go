package httpd

import (
	"context"
	"net/http"
	"testing"
	"time"

	"familytree/internal/tree"
)

// The routes that replace the whole tree (import confirmation, restore,
// repair) and the revert's dry run answer within their time even while a
// photo is being decoded the whole time: 429 import-busy, and the tree is
// as it was. Before, the confirmation waited for up to 3 minutes on a
// route that the server (and nginx) give 60 seconds, and could replace the
// tree after the administrator's page had been told it failed.
func TestWholeTreeRoutesAnswerWithinTheirTime(t *testing.T) {
	e := newAPIEnv(t, envOptions{fixture: "small"})
	admin := e.firstAdmin()
	slot := make(chan struct{}, 1)
	slot <- struct{}{}
	exclusive := func(ctx context.Context) (func(), error) {
		select {
		case <-slot:
			return func() { slot <- struct{}{} }, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if err := e.tree.Close(); err != nil {
		t.Fatal(err)
	}
	var err error
	if e.tree, err = tree.Open(e.store, tree.ServiceOptions{Now: e.clock.Now, CheckMedia: e.media.CheckImported, Exclusive: exclusive}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = e.tree.Close() })
	if e.srv, err = New(Options{Config: testConfig(), Web: testWeb(), Logger: e.srv.log, Auth: e.auth, Tree: e.tree, Media: e.media, Store: e.store, Backup: e.backup, Now: e.clock.Now}); err != nil {
		t.Fatal(err)
	}
	saved := replaceBudget
	replaceBudget = 300 * time.Millisecond
	t.Cleanup(func() { replaceBudget = saved })

	snap, err := e.tree.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.tree.Apply(admin.account, e.tree.Rev(), func(tr *tree.Tree) (tree.ChangeSet, error) {
		return tr.EditPerson(homePerson, tree.Facts{Given: tree.Str("Benedek")})
	}); err != nil {
		t.Fatal(err)
	}
	var plan importPlanJSON
	admin.importFile([]byte(e.treeFile()), "application/x-gedcom").ok().into(&plan)
	before, rev := e.treeFile(), e.tree.Rev()

	<-slot // a photo is being decoded, and it goes on
	start := time.Now()
	for _, c := range []struct {
		path string
		body any
	}{
		{"/api/admin/import/confirm", map[string]any{"token": plan.Token}},
		{"/api/admin/snapshots/restore", map[string]any{"snapshot": snap}},
		{"/api/admin/repair", map[string]any{}},
		{"/api/admin/history/revert", map[string]any{"account": admin.account, "since": "2000-01-01T00:00:00Z", "dryRun": true}},
	} {
		r := admin.post(c.path, c.body).refused(http.StatusTooManyRequests, CodeImportBusy)
		if r.header.Get("Retry-After") == "" {
			t.Errorf("%s: no Retry-After", c.path)
		}
	}
	if d := time.Since(start); d > 20*time.Second {
		t.Errorf("four busy answers took %v", d)
	}
	if e.treeFile() != before || e.tree.Rev() != rev {
		t.Fatal("a busy answer changed the tree")
	}
	slot <- struct{}{}
	// The token still holds.
	admin.post("/api/admin/import/confirm", map[string]any{"token": plan.Token}).ok()
}
