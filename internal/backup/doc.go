// Package backup is the application's part of the nightly backup
// (the runbook is docs/OPERATIONS.md, "Backups"): one consistent bundle of the data folder from the running
// server, the check of a bundle and of a restored folder, and the record of
// the host's backup runs that /healthz and the admin page read.
//
// # The bundle
//
// The host asks the running server for it over the control socket
// ("familytree backup", internal/control) and stores what comes back. It is
// a gzip-compressed tar archive:
//
//	journal/ logs/ snapshots/ state/      folder entries, always all four
//	tree.ged                              absent on a site without a tree yet
//	state/*                               accounts, sessions, settings, ...
//	journal/*                             the change journal (and rotated files)
//	snapshots/*                           daily and forced snapshots
//	logs/audit*                           the audit log
//	MANIFEST.json                         always the last entry
//
// media/ and trash/ are not in it: the photos never change once stored and
// are named by the SHA-256 of their content, so the host copies them itself,
// beside the bundle: media/, then trash/, then media/ again, so that a photo
// moving between the two while it copies is not missed. The manifest lists
// every photo the tree refers to with its size, the photos only the bundled
// snapshots mention (in trash/: restoring such a snapshot needs them), so
// that a restore can be checked for completeness (RestoreCheck, which finds
// each in media/ or trash/), and the photos the tree refers to but that were
// not there to begin with.
//
// Consistency: Prepare holds the tree (tree.Service.Hold) and, inside it, the
// accounts (auth.Service.Hold), and opens every file while both are held;
// then it lets go and Write streams the open files. The journal and the
// audit log only ever grow and are read up to the size they had at that
// moment; every other file is replaced by renaming, so the open file keeps
// its content. Tree, journal, xref counters, snapshots, accounts, sessions
// and audit log therefore all belong to one moment, and a long download
// holds nobody up. A tree that needs an administrator is backed up all the
// same, and the manifest says so.
//
// Determinism: entries in a fixed order (folder entries, then tree.ged,
// state/, journal/, snapshots/, logs/, each by name, then MANIFEST.json),
// all with the bundle's time, mode 0600 (folders 0700) and owner 65532; the
// gzip header carries no name and no time. The same data at the same
// second gives the same bytes; the first bundle notes that backups have
// started (state/backup.json) before it opens the files, so it is no
// exception.
//
// The manifest (Manifest) gives the format, the application's version, the
// time in UTC, the tree's revision and state, its canonical hash (the
// SHA-256 of tree.Tree.CanonicalDump, which does not depend on xref
// numbers), counts, and the size and SHA-256 of every file. Verify checks a
// bundle against it: a flipped byte, a missing or an extra file, a bundle
// cut short (its manifest is last) all fail.
//
// # The record of backup runs, and health
//
// The host script tells the server how its run went ("familytree backup
// --record ok|failed", Record). The record is state/backup.json. Status is
// what the admin page shows; Health is the part of /healthz: 503 while
// Status.Overdue. The rule (Status, statusFile.status):
//
//   - The 48 hours (MaxAge) count from the latest successful run.
//   - Before the first successful run they count from the moment backups
//     became due on this data folder: the first start of the server with a
//     tree in it, the first bundle asked for or outcome recorded.
//   - Before any of those (no tree yet), the site is new and not overdue.
//
// So a freshly deployed site is healthy until it has a tree, a site whose
// timer was never set up is unhealthy 48 hours after its first start with a
// tree, and a site whose timer stopped is unhealthy 48 hours after its last
// good run. A record that cannot be read counts as "started now". "ok" is
// accepted only when this server has written a bundle within the 48 hours
// (ErrNoBundle).
package backup
