package tree

import (
	"bytes"
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

// gate is a stand-in for the photo pipeline's decode slot
// (ServiceOptions.Exclusive): one holder at a time.
type gate struct {
	free        chan struct{}
	held, taken atomic.Int32
	onGrant     func() // called once the slot is granted, if set
}

func newGate() *gate {
	g := &gate{free: make(chan struct{}, 1)}
	g.free <- struct{}{}
	return g
}

func (g *gate) exclusive(ctx context.Context) (func(), error) {
	select {
	case <-g.free:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	g.held.Add(1)
	g.taken.Add(1)
	if g.onGrant != nil {
		g.onGrant()
	}
	return func() { g.held.Add(-1); g.free <- struct{}{} }, nil
}

func isBusy(err error) bool {
	var ie *ImportError
	return errors.As(err, &ie) && ie.Code == ImportBusy
}

// A restore, a repair and the revert's dry run each build a second whole
// tree in memory, as an import does: they do so only while they hold
// Exclusive (no photo is decoded meanwhile), and let go afterwards. When
// they cannot get it in time they answer ImportBusy and nothing changes.
func TestWholeTreeWorkHoldsExclusive(t *testing.T) {
	g := newGate()
	e := small(t, func(o *ServiceOptions) { o.Exclusive = g.exclusive })
	snap, err := e.svc.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	given := "Bence"
	e.apply("zoli", edit("I28", Facts{Given: &given}))

	check := func(what string, want int32) {
		t.Helper()
		if g.taken.Load() != want || g.held.Load() != 0 {
			t.Errorf("%s: Exclusive taken %d times (want %d), %d still held", what, g.taken.Load(), want, g.held.Load())
		}
		g.taken.Store(0)
	}
	g.taken.Store(0)
	if _, err := e.svc.PlanRevertBy("nobody", time.Time{}); err != nil {
		t.Fatal(err)
	}
	check("dry run with nothing to revert", 0)
	if plan, err := e.svc.PlanRevertBy("zoli", time.Time{}); err != nil || len(plan.Reverted) != 1 {
		t.Fatalf("dry run: %+v %v", plan, err)
	}
	check("dry run", 1)
	if _, err := e.svc.RepairTree("admin"); err != nil {
		t.Fatal(err)
	}
	check("repair", 1)
	if _, err := e.svc.Restore("admin", snap); err != nil {
		t.Fatal(err)
	}
	check("restore", 1)

	// The slot is busy (a photo is being decoded) and stays so.
	<-g.free
	e.apply("zoli", edit("I28", Facts{Given: Str("Benedek")}))
	before, rev := e.disk(TreeFile), e.svc.Rev()
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := e.svc.RestoreContext(ctx, "admin", snap); !isBusy(err) {
		t.Errorf("restore while the slot is busy: %v, want ImportBusy", err)
	}
	if _, err := e.svc.RepairTreeContext(ctx, "admin"); !isBusy(err) {
		t.Errorf("repair while the slot is busy: %v, want ImportBusy", err)
	}
	if _, err := e.svc.PlanRevertByContext(ctx, "zoli", time.Time{}); !isBusy(err) {
		t.Errorf("dry run while the slot is busy: %v, want ImportBusy", err)
	}
	if e.disk(TreeFile) != before || e.svc.Rev() != rev {
		t.Errorf("busy refusals changed the tree")
	}
	g.free <- struct{}{}
	e.consistent()
}

// A restore waits for Exclusive without the tree's lock: readers and
// editors go on meanwhile. What they changed is replaced by the restore
// all the same, but the xref numbers they used are not handed out again.
func TestRestoreWaitsWithoutTheLock(t *testing.T) {
	g := newGate()
	e := small(t, func(o *ServiceOptions) { o.Exclusive = g.exclusive })
	snap, err := e.svc.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	<-g.free // a photo is being decoded
	done := make(chan error, 1)
	go func() {
		_, err := e.svc.Restore("admin", snap)
		done <- err
	}()
	time.Sleep(50 * time.Millisecond) // the restore is waiting by now
	edited := make(chan struct{})
	go func() {
		_ = e.svc.ViewModel()
		e.apply("zoli", addChildOf("I28", Facts{Given: Str("Lili"), Surname: Str("Kerekes")}))
		close(edited)
	}()
	select {
	case <-edited:
	case <-time.After(10 * time.Second):
		t.Fatal("an edit waited for a restore that waits for the photo pipeline")
	}
	after := e.svc.mergedCounters()
	g.free <- struct{}{}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	raw, err := e.svc.ReadSnapshot(snap)
	if err != nil {
		t.Fatal(err)
	}
	if e.disk(TreeFile) != string(raw) {
		t.Errorf("tree.ged is not the snapshot after the restore")
	}
	now := e.svc.mergedCounters()
	for prefix, n := range after {
		if now[prefix] < n {
			t.Errorf("counter %s went back from %d to %d: an xref could be handed out twice", prefix, n, now[prefix])
		}
	}
	e.consistent()
}

// Once the request has ended (the administrator's page has given up, or the
// route's time is over) the import is not carried out: the tree is never
// replaced behind an answer that did not arrive. The token stays good.
func TestConfirmAfterTheRequestEndedChangesNothing(t *testing.T) {
	g := newGate()
	e := small(t, func(o *ServiceOptions) { o.Exclusive = g.exclusive })
	upload := []byte(e.disk(TreeFile))
	given := "Bence"
	e.apply("zoli", edit("I28", Facts{Given: &given}))
	plan, err := e.svc.AnalyzeImport("admin", "", bytes.NewReader(upload), ImportOptions{})
	if err != nil {
		t.Fatal(err)
	}
	before, rev := e.disk(TreeFile), e.svc.Rev()

	ctx, cancel := context.WithCancel(context.Background())
	g.onGrant = cancel // the time runs out while the file is read in
	if _, err := e.svc.CommitImportContext(ctx, "admin", plan.Token); !isBusy(err) {
		t.Fatalf("confirmation whose request ended: %v, want ImportBusy", err)
	}
	ctx, cancel = context.WithCancel(context.Background())
	g.onGrant = cancel
	snap, err := e.svc.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.RestoreContext(ctx, "admin", snap); !isBusy(err) {
		t.Fatalf("restore whose request ended: %v, want ImportBusy", err)
	}
	g.onGrant = nil
	if e.disk(TreeFile) != before || e.svc.Rev() != rev || g.held.Load() != 0 {
		t.Fatalf("a request that had ended changed the tree")
	}
	if _, err := e.svc.CommitImport("admin", plan.Token); err != nil {
		t.Fatalf("the same token afterwards: %v", err)
	}
	if e.disk(TreeFile) == before {
		t.Errorf("the confirmed import did not replace the tree")
	}
	e.consistent()
}
