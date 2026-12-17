package tree

import (
	"errors"
	"math/rand/v2"
	"os"
	"path/filepath"
	"testing"
)

// ValidationOutEnv names a folder; when it is set, TestValidationSamples
// writes the files there that the external strict GEDCOM 5.5.1 validator
// (tools/gedvalidate, the ged-validate stage of the Dockerfile) then checks.
const ValidationOutEnv = "FT_VALIDATION_OUT"

// Strict external validation: an empty tree, a
// one-person tree and the 2,000-person fixture after 200 random operations
// must pass a strict GEDCOM 5.5.1 validator with zero errors. The files are
// produced here by the service, exactly as it stores and exports them;
// every one of them also passes this package's own strict reader.
func TestValidationSamples(t *testing.T) {
	out := os.Getenv(ValidationOutEnv)
	sample := func(name string, e *env) {
		t.Helper()
		data, _, err := e.svc.Export()
		if err != nil {
			t.Fatal(err)
		}
		if e.has(TreeFile) && e.disk(TreeFile) != string(data) {
			t.Fatalf("%s: the export is not the stored file", name)
		}
		if errs := strictCheck(data); len(errs) != 0 {
			t.Errorf("%s: %d findings of the strict reader, first: %s", name, len(errs), errs[0])
		}
		if out == "" {
			return
		}
		if err := os.MkdirAll(out, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(out, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
		t.Logf("wrote %s (%d bytes)", filepath.Join(out, name), len(data))
	}

	// An empty tree: what the export gives before anybody was added.
	empty := newEnv(t)
	sample("empty.ged", empty)

	// A one-person tree: "Start with yourself".
	one := newEnv(t)
	if _, err := one.svc.StartWithYourself("admin", Facts{
		Given: Str("Ilona"), Surname: Str("Szűcs"), Sex: Str(SexFemale),
		Birth: DatePtr(Date{Y: 1961, M: 10, D: 7}), BirthPlace: Str("Hódmezővásárhely"),
	}); err != nil {
		t.Fatal(err)
	}
	sample("one-person.ged", one)

	// The 2,000-person fixture after 200 random operations, every one of
	// them through the service: journal, save, and now and then an undo.
	big := newEnv(t)
	big.load("admin", "big.ged", readFixture(t, "big.ged"))
	rng := rngChooser{rand.New(rand.NewPCG(2026, 12))}
	actors := []string{"anna", "béla", "réka"}
	const want = 200
	done, undone, refused := map[string]int{}, 0, 0
	for total, tries := 0, 0; total < want; tries++ {
		if tries > 20*want {
			t.Fatalf("only %d of %d operations went through in %d tries", total, want, tries)
		}
		actor := actors[rng.intn(len(actors))]
		if rng.intn(12) == 0 {
			if _, err := big.svc.Undo(actor, 0); err == nil {
				undone++
				total++
			} else if !errors.Is(err, ErrNothingToUndo) && !errors.Is(err, ErrConflict) {
				t.Fatalf("undo: %v", err)
			}
			continue
		}
		var name string
		res, err := big.svc.Apply(actor, big.svc.Rev(), func(tr *Tree) (ChangeSet, error) {
			n, op := randomOp(rng, tr, nil)
			name = n
			return op()
		})
		if err != nil {
			if _, unexpected := refusal(err); unexpected {
				t.Fatalf("%s: %v", name, err)
			}
			refused++
			continue
		}
		if res.Rev != big.svc.Rev() {
			t.Fatalf("%s: revision %d, the service is at %d", name, res.Rev, big.svc.Rev())
		}
		done[name]++
		total++
	}
	if len(done) < 10 || undone == 0 || refused == 0 {
		t.Errorf("the mix is too thin: %v, %d undone, %d refused", done, undone, refused)
	}
	t.Logf("operations: %v; %d undone, %d refused", done, undone, refused)
	big.consistent()
	sample("big-after-200-operations.ged", big)

	// The journal tells the same story after a restart.
	rev := big.svc.Rev()
	big = big.reopen()
	if big.svc.Rev() != rev || big.svc.Status().State != StateReady {
		t.Errorf("after a restart: %+v, want ready at revision %d", big.svc.Status(), rev)
	}
	if n := len(big.lines()); n != want+1 {
		t.Errorf("%d journal lines, want %d (the import and %d changes)", n, want+1, want)
	}
}
