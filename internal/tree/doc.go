// Package tree is the family tree itself: people, families and the rules
// for changing them, on top of the lossless GEDCOM lines of internal/gedcom.
//
// # The model
//
// A Tree wraps a gedcom.Document. It keeps an index of the people (INDI
// records) and families (FAM records) and of the links between them, and it
// reads everything else (names, dates, photos) from the lines when asked.
// Nothing is copied away from the lines, so whatever another program wrote
// into a record (sources, custom tags, odd dates) is still there when the
// file is saved.
//
//	doc, _ := gedcom.Parse(treeGed)
//	t := tree.Load(doc, tree.Options{Counters: saved})
//	if !t.Writable() { ... t.Problems() ... }     // read-only, "needs admin"
//	vm := t.ViewModel()                           // what GET /api/tree returns
//
// A Tree is not safe for concurrent use. The caller holds a lock: readers
// (ViewModel, Person) may share it, an operation needs it exclusively.
//
// # Operations
//
// Every change is one method call and one transaction:
//
//	AddPerson, EditPerson, DeletePerson
//	AddParent, AddSpouse, AddChild, AddSibling   (a new person or an existing one)
//	RemoveFromFamily                             (remove a relationship, keep both people)
//	SetMarriage
//	AddPhoto, SetMainPhoto, RemovePhoto
//	Repair                                       (import: fix what can be fixed)
//	Revert                                       (undo: put a ChangeSet's old records back)
//
// An operation first checks everything it can refuse for (unknown ids, a
// full family, a link that would make somebody their own ancestor) and only
// then touches the lines: exactly the lines the change needs, in the records
// concerned. FAMS and FAMC lines are always written together with the
// HUSB, WIFE and CHIL lines they mirror. If anything goes wrong after the
// first line was touched, the records are put back as they were.
//
// A fact that is sent back as it was read (the form shows a person and
// returns every field) changes no line: values are compared by what they
// mean, so a date or a note that another program spelt its own way is not
// respelt by an edit of something else. Partners stand in the slot of their
// sex when it is known (HUSB for a man, WIFE for a woman), also when the sex
// is corrected after they were linked; two partners of the same or of
// unknown sex stay as they are.
//
// It returns a ChangeSet: the text of every record that changed, before and
// after. That is what the journal stores and what Revert takes back.
//
// Refusals are errors to test with errors.Is: ErrNotFound, ErrInvalid,
// ErrCycle, ErrFull, ErrAlreadyLinked, ErrNotLinked, ErrChoose,
// ErrBothHaveParents, ErrReadOnly, ErrConflict.
//
// # Identifiers
//
// People and families are addressed by their GEDCOM xref without the @
// signs ("I12", "F3"). New xrefs come from Counters, which only ever grow:
// the number of a deleted person is not given out again, in this run or
// after a restart (save Counters before the tree; see SaveCounters). Every
// person also carries a _UID line, written when the person is created and,
// for imported files, by Repair. Accounts refer to people by that value,
// which survives a round trip through programs that renumber xrefs.
//
// # Validation
//
// Validate checks the whole tree and returns a list of Problems instead of
// failing: links that point nowhere, links written on one side only, a
// family with three partners, people who are their own ancestor. Load runs
// it; with any problem of severity "error" the tree is read-only until
// Repair (import) or an administrator has dealt with it. All traversals are
// loops with a visited set, never recursion, so a damaged file cannot
// overflow the stack.
//
// # The service
//
// Service (Open) is the single writer of tree.ged in a data folder and what
// the rest of the application talks to. Readers get the view-model under a
// read lock; every change goes through Apply with the account that makes it
// and the revision it was based on (a stale revision is a *StaleError, the
// API's 409), and is saved in this order: xref counters, one journal line
// (flushed, with the SHA-256 of the file before and after), tree.ged
// (atomically), and only then the answer. At start the hash of the file
// tells whether the last journal line reached it; a line that did not is
// marked as dropped, a file nobody journalled is recorded as an outside
// change. See journal.go.
//
// On top of the journal: Undo (an account's own latest change, if its
// records are untouched since), History, RevertBy (everything by one
// account since a time), CreatedBy. Undo and RevertBy stop at an entry that
// replaced the whole tree (an import, a restored snapshot, a repair, a file
// changed outside the application): what was done before was done to
// another tree. An undo that would bring back a pointer to a record somebody
// has deleted since is refused as a conflict. A journal that is damaged
// does not stop the start either: lines that cannot be read are skipped,
// a file that cannot be read is moved aside (journal/damaged-...), Status
// says so, and the tree is served as the file has it. On top of snapshots (gzipped copies of
// tree.ged, daily and before every whole-tree replacement; snapshot.go):
// Restore, and with it "undo import". Maintain does the daily snapshot and
// the retention of snapshots, trashed photos and imported files
// (housekeeping.go). The life of a tree is in lifecycle.go: empty start,
// StartWithYourself, the two-step import (AnalyzeImport, CommitImport) of a
// GEDCOM file or of our own ZIP export, Export and ExportZIP, RepairTree.
//
// A tree.ged that cannot be read strictly, fails validation, announces
// another GEDCOM version than 5.5 or 5.5.1, or has people without a _UID of
// their own (a file put there by hand) does not stop the start: the service
// comes up read-only (StateNeedsAdmin), shows what a tolerant reader makes
// of the file, and offers the administrator RepairTree, Restore and an
// import as ways out.
//
// Storage that runs full is handled where it happens and reported in
// Status and by Maintain, not only logged: a snapshot that does not fit
// makes the oldest snapshots give way (never the newest few), a photo that
// cannot move between media/ and trash/ is remembered and moved by a later
// Maintain, and a ZIP import copies its photos as streams, checks that they
// fit before it changes anything, and accepts only photos that are stored
// in the archive without compression, as ExportZIP writes them.
package tree
