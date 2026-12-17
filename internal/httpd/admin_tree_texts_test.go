package httpd

import (
	"testing"

	"familytree/internal/auth"
	"familytree/internal/gedcom"
	"familytree/internal/i18n"
	"familytree/internal/tree"
)

// TestAdminTreeTexts: every code the tree's admin routes can send has its own
// sentence in both catalogues (web/src/lib/admin/tree-words.ts picks them by
// code): what an import or a repair mended, what is wrong with a tree, why
// tree.ged is not accepted, why a photo stayed in the trash, why an import
// was refused, and every event of the audit log. The frontend's test checks
// its own lists; this one checks the server's constants, so that a new code
// added here without a sentence fails.
func TestAdminTreeTexts(t *testing.T) {
	cats, err := i18n.Load()
	if err != nil {
		t.Fatal(err)
	}
	var keys []string
	add := func(prefix string, codes ...string) {
		for _, code := range codes {
			keys = append(keys, prefix+code)
		}
	}
	for _, code := range []gedcom.RepairCode{
		gedcom.RepairCharset, gedcom.RepairBOM, gedcom.RepairLineEndings, gedcom.RepairUnicodeForm,
		gedcom.RepairHeadChar, gedcom.RepairLongLines, gedcom.RepairCharsetMismatch,
		gedcom.RepairInvalidBytes, gedcom.RepairSplitChars, gedcom.RepairControlChars,
		gedcom.RepairLeadingSpace, gedcom.RepairBlankLines, gedcom.RepairSpacing, gedcom.RepairNoLevel,
		gedcom.RepairLevelJump, gedcom.RepairDuplicateXref, gedcom.RepairMissingHead,
		gedcom.RepairHeadMoved, gedcom.RepairExtraHead, gedcom.RepairMissingTrailer,
		gedcom.RepairAfterTrailer, gedcom.RepairExtraTrailer, gedcom.RepairTrailingText,
	} {
		add("admin.mend.", string(code))
	}
	add("admin.mend.",
		tree.RepairUIDAdded, tree.RepairUIDRenewed, tree.RepairDanglingRemoved,
		tree.RepairDuplicateRemoved, tree.RepairPartnerRemoved, tree.RepairLinkCompleted,
		tree.RepairOneSidedRemoved)
	add("admin.problem.",
		tree.ProblemDanglingLink, tree.ProblemOneSidedLink, tree.ProblemDuplicateLink,
		tree.ProblemTooManyPartners, tree.ProblemCycle, tree.ProblemMissingUID,
		tree.ProblemDuplicateUID, tree.ProblemMore)
	add("admin.loadProblem.",
		tree.LoadNotCanonical, tree.LoadGedcomVersion, tree.LoadUIDs, tree.LoadUnreadable)
	add("admin.trash.kept.",
		tree.KeptSnapshot, tree.KeptInTree, tree.KeptUndo, tree.KeptNotInTrash, tree.KeptFailed)
	add("admin.revert.skip.", "conflict", "cycle", "invalid", "replaced", "photo-gone")
	// The import's refusals reach the page as "import-<code>"; busy and
	// too-large have sentences with numbers (admin.tree.error.busy,
	// admin.import.error.too-large), storage-full is the shared 507. The
	// HTTP API does not ask to merge today, but merge-not-supported is one of
	// the tree service's refusals and the page has a sentence for it
	// (tree-words.ts), so it is checked like the others.
	add("admin.import.error.",
		tree.ImportGedcom7, tree.ImportNotGedcom, tree.ImportCharset, tree.ImportTooLarge,
		tree.ImportSyntax, tree.ImportZip, tree.ImportInvalidTree, tree.ImportToken,
		tree.ImportMerge)
	keys = append(keys, "admin.tree.error.busy", "admin.tree.error.storageFull")
	add("admin.audit.event.",
		auth.EventBootstrap, auth.EventRecovery, auth.EventSignIn, auth.EventJoin,
		auth.EventSignOut, auth.EventSessionEnd, auth.EventSignOutAll, auth.EventAccountCreate,
		auth.EventAccountUpdate, auth.EventRoleChange, auth.EventAccountDisable,
		auth.EventAccountEnable, auth.EventInviteCreate, auth.EventInviteEnd, auth.EventStepUp,
		auth.EventPasswordSet, auth.EventPasswordClear, auth.EventContactSet,
		auth.EventNoticesRead, auth.EventAuditGap,
		auditEventImport, auditEventExport, auditEventRestore, auditEventRevert,
		auditEventRepair, auditEventSnapshot, auditEventTrashRes, auditEventPurge,
		auditEventSweep, auditEventRefused, auditEventCSRF, auditEventRateLimit,
		auditEventTreeStart)
	for _, lang := range i18n.Langs() {
		for _, key := range keys {
			if cats[lang][key] == "" {
				t.Errorf("%s: no text for %s", lang, key)
			}
		}
	}
}
