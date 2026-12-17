package httpd

import (
	"net/http"
	"time"

	"familytree/internal/auth"
	"familytree/internal/media"
)

// Shorthands for the table below.
const (
	anybody = auth.Role("")
	viewer  = auth.RoleViewer
	editor  = auth.RoleEditor
	admin   = auth.RoleAdmin

	get  = http.MethodGet
	post = http.MethodPost
)

// apiRoutes is the API: every route with who may call it. The table is the
// authorisation matrix (the tests in api_matrix_test.go walk it line by
// line) and docs/API.md describes the same lines for the frontend.
//
//	role     the least role; anybody = no session needed (the anonymous
//	         surface: GET /api/public and POST /api/join, nothing else)
//	stepUp   also the admin window (the admin password within 30 minutes)
//	limit    limitEdit: counts against the account's edit budget;
//	         limitUpload: against its photo budget
//	rule     a check on the thing addressed, run after the body is read
//	noHead   a HEAD request is a 404 (downloads that would do all their
//	         work for nothing)
//
// A GET takes no body; a POST takes one JSON object ("{}" when the route
// needs nothing), at most 256 kB, except the upload, which takes the raw
// picture (bodyTypes) and reads it itself.
func (s *Server) apiRoutes() []route {
	ownPerson := &rule{name: "own-person", check: s.ruleDeletePerson}
	ownChange := &rule{name: "own-change", check: s.ruleUndo}

	return []route{
		// Anonymous. Nothing here comes near a password or a name in the
		// tree.
		{method: get, path: "/api/public", role: anybody, h: reads(s.apiPublic)},
		{method: post, path: "/api/join", role: anybody, limit: limitJoin, h: takes(s.apiJoin)},

		// The signed-in member's own session.
		{method: get, path: "/api/me", role: viewer, h: reads(s.apiMe)},
		{method: post, path: "/api/me", role: viewer, h: takes(s.apiSetPreferences)},
		{method: post, path: "/api/signout", role: viewer, h: takes(s.apiSignOut)},

		// Reading the tree.
		{method: get, path: "/api/tree", role: viewer, h: reads(s.apiTree)},
		{method: get, path: "/api/people/{id}", role: viewer, h: reads(s.apiPerson)},

		// Changing the tree. Every body carries "rev", the revision the
		// change was made against.
		{method: post, path: "/api/people/{id}", role: editor, limit: limitEdit, h: takes(s.apiEditPerson)},
		{method: post, path: "/api/people/{id}/relatives", role: editor, limit: limitEdit, h: takes(s.apiAddRelative)},
		{method: post, path: "/api/people/{id}/delete", role: editor, limit: limitEdit, rule: ownPerson, h: takes(s.apiDeletePerson)},
		{method: post, path: "/api/families/{id}", role: editor, limit: limitEdit, h: takes(s.apiSetMarriage)},
		{method: post, path: "/api/families/{id}/remove", role: editor, limit: limitEdit, h: takes(s.apiRemoveRelationship)},
		{method: post, path: "/api/undo", role: editor, limit: limitEdit, rule: ownChange, h: takes(s.apiUndo)},
		{method: post, path: "/api/tree/start", role: admin, stepUp: true, limit: limitEdit, h: takes(s.apiStartWithYourself)},

		// Photos (api_media.go). An upload is the one request whose body
		// is not JSON: the picture itself, of one of the image types, past
		// the same cross-origin and header checks as every other change.
		// Photos are served to signed-in members only, by id.
		{method: post, path: "/api/media/upload", role: editor, limit: limitUpload, bodyTypes: photoTypes, time: uploadTime, h: streams(s.apiUpload)},
		{method: get, path: "/api/media/{id}", role: viewer, time: photoTime, h: reads(s.apiPhoto(media.Full))},
		{method: get, path: "/api/media/{id}/thumb", role: viewer, time: photoTime, h: reads(s.apiPhoto(media.Thumb))},
		{method: get, path: "/api/media/{id}/avatar", role: viewer, time: photoTime, h: reads(s.apiPhoto(media.Avatar))},
		{method: get, path: "/api/people/{id}/photos", role: viewer, h: reads(s.apiPersonPhotos)},
		{method: post, path: "/api/people/{id}/photos", role: editor, limit: limitEdit, h: takes(s.apiAddPhoto)},
		{method: post, path: "/api/people/{id}/photos/main", role: editor, limit: limitEdit, h: takes(s.apiMainPhoto)},
		{method: post, path: "/api/people/{id}/photos/remove", role: editor, limit: limitEdit, h: takes(s.apiRemovePhoto)},
		{method: post, path: "/api/people/{id}/photos/order", role: editor, limit: limitEdit, h: takes(s.apiOrderPhotos)},

		// The admin password (step-up). Only a signed-in administrator
		// reaches these. Setting the first password takes a device that
		// signed in with the invite issued for it (auth.Service.SetPassword).
		{method: get, path: "/api/admin/stepup", role: admin, h: reads(s.apiStepUpState)},
		{method: post, path: "/api/admin/stepup", role: admin, h: takes(s.apiStepUp)},
		{method: post, path: "/api/admin/stepup/password", role: admin, h: takes(s.apiSetPassword)},
		{method: post, path: "/api/admin/stepup/end", role: admin, h: takes(s.apiEndStepUp)},

		// Accounts, invites and devices. Reading them takes the admin
		// window like changing them: the list holds every member's name,
		// sign-in state and devices, and a device that is merely signed in
		// to an administrator's account (a link that was passed on) must
		// not get it.
		{method: get, path: "/api/admin/accounts", role: admin, stepUp: true, h: reads(s.apiAccounts)},
		{method: post, path: "/api/admin/accounts", role: admin, stepUp: true, h: takes(s.apiCreateAccount)},
		{method: get, path: "/api/admin/accounts/{id}", role: admin, stepUp: true, h: reads(s.apiAccount)},
		{method: post, path: "/api/admin/accounts/{id}", role: admin, stepUp: true, h: takes(s.apiUpdateAccount)},
		{method: post, path: "/api/admin/accounts/{id}/role", role: admin, stepUp: true, h: takes(s.apiSetRole)},
		{method: post, path: "/api/admin/accounts/{id}/disable", role: admin, stepUp: true, h: takes(s.apiDisableAccount)},
		{method: post, path: "/api/admin/accounts/{id}/enable", role: admin, stepUp: true, h: takes(s.apiEnableAccount)},
		{method: post, path: "/api/admin/accounts/{id}/invite", role: admin, stepUp: true, h: takes(s.apiNewInvite)},
		{method: post, path: "/api/admin/accounts/{id}/invite/end", role: admin, stepUp: true, h: takes(s.apiEndInvite)},
		{method: post, path: "/api/admin/accounts/{id}/devices/{device}/signout", role: admin, stepUp: true, h: takes(s.apiSignOutDevice)},
		{method: post, path: "/api/admin/accounts/{id}/password/clear", role: admin, stepUp: true, h: takes(s.apiClearPassword)},

		// Notices, settings, the audit log. The notices are the one part
		// of the admin area an administrator reads without the password:
		// they are the warning ("a new device signed in") that has to
		// reach every administrator's device, behind the banner whose
		// count is in GET /api/me. Marking them as read takes the window,
		// so that a stolen session cannot make a warning disappear.
		{method: get, path: "/api/admin/notices", role: admin, h: reads(s.apiNotices)},
		{method: post, path: "/api/admin/notices/read", role: admin, stepUp: true, h: takes(s.apiMarkNoticesRead)},
		{method: get, path: "/api/admin/settings", role: admin, stepUp: true, h: reads(s.apiSettings)},
		{method: post, path: "/api/admin/settings", role: admin, stepUp: true, h: takes(s.apiSetSettings)},
		{method: get, path: "/api/admin/audit", role: admin, stepUp: true, h: reads(s.apiAudit)},

		// The tree as a whole (api_admin_tree.go). An import is analysed
		// from the raw file first and carried out by its token; it, a
		// restore, a revert and a repair each keep a forced snapshot of
		// the tree as it was. The export and the downloads are streamed.
		{method: post, path: "/api/admin/import", role: admin, stepUp: true, bodyTypes: importTypes, time: importTime, h: streams(s.apiImport)},
		{method: post, path: "/api/admin/import/confirm", role: admin, stepUp: true, limit: limitEdit, h: takes(s.apiConfirmImport)},
		{method: get, path: "/api/admin/export", role: admin, stepUp: true, time: downloadTime, noHead: true, h: reads(s.apiExport)},
		{method: get, path: "/api/admin/history", role: admin, stepUp: true, h: reads(s.apiHistory)},
		{method: post, path: "/api/admin/history/revert", role: admin, stepUp: true, limit: limitEdit, h: takes(s.apiRevert)},
		{method: get, path: "/api/admin/snapshots", role: admin, stepUp: true, h: reads(s.apiSnapshots)},
		{method: post, path: "/api/admin/snapshots", role: admin, stepUp: true, limit: limitEdit, h: takes(s.apiTakeSnapshot)},
		{method: post, path: "/api/admin/snapshots/restore", role: admin, stepUp: true, limit: limitEdit, h: takes(s.apiRestore)},
		{method: get, path: "/api/admin/snapshots/{name}", role: admin, stepUp: true, time: downloadTime, noHead: true, h: reads(s.apiSnapshotFile)},
		{method: post, path: "/api/admin/repair", role: admin, stepUp: true, limit: limitEdit, h: takes(s.apiRepair)},
		{method: get, path: "/api/admin/trash", role: admin, stepUp: true, h: reads(s.apiTrash)},
		{method: get, path: "/api/admin/trash/{id}", role: admin, stepUp: true, time: photoTime, h: reads(s.apiTrashedPhoto)},
		{method: post, path: "/api/admin/trash/restore", role: admin, stepUp: true, limit: limitEdit, h: takes(s.apiTrashRestore)},
		{method: post, path: "/api/admin/trash/purge", role: admin, stepUp: true, limit: limitEdit, h: takes(s.apiPurge)},
		{method: post, path: "/api/admin/media/sweep", role: admin, stepUp: true, limit: limitEdit, h: takes(s.apiSweepMedia)},

		// What the admin page and its banner show without the admin
		// window, like the notices: counts, codes and times, no names.
		{method: get, path: "/api/admin/status", role: admin, h: reads(s.apiStatus)},
		{method: get, path: "/api/admin/storage", role: admin, h: reads(s.apiStorage)},
		// The About page of every member: the version and two counts.
		{method: get, path: "/api/about", role: viewer, h: reads(s.apiAbout)},
	}
}

// registerAPI puts the table on the router.
func (s *Server) registerAPI(mux *http.ServeMux) {
	s.table = s.apiRoutes()
	for i := range s.table {
		rt := &s.table[i]
		if rt.method != get && rt.method != post {
			panic("httpd: the API uses GET and POST only, not " + rt.pattern())
		}
		var opts []routeOption
		if len(rt.bodyTypes) > 0 {
			opts = append(opts, accepts(rt.bodyTypes...))
		}
		if !rt.time.isZero() {
			opts = append(opts, within(rt.time))
		}
		s.handle(mux, rt.pattern(), s.serveRoute(rt), opts...)
	}
}

// --- rules -----------------------------------------------------------------------

// creators answers "who added this record, and when" for the delete rule,
// from the tree's index in memory.
type creators struct{ s *Server }

func (c creators) CreatedBy(xref string) (actor string, when time.Time, ok bool, err error) {
	if t := c.s.tree.Trail(xref).Created; t != nil {
		return t.Actor, t.Time, true, nil
	}
	return "", time.Time{}, false, nil
}

// changes answers "which is this account's latest change" for the undo
// rule.
func (s *Server) changes() auth.Changes {
	return auth.ChangesFunc(func(actor string) (int64, bool, error) {
		t, _, ok := s.tree.LatestBy(actor)
		return t.Seq, ok, nil
	})
}

// ruleDeletePerson: an editor deletes only people they added themselves in
// the last 24 hours; an administrator anybody, with the admin window open
// (auth.Service.MayDeletePerson).
func (s *Server) ruleDeletePerson(c *call) error {
	return s.auth.MayDeletePerson(c.id, creators{s}, c.r.PathValue("id"))
}

// ruleUndo: everybody, administrators too, undoes only their own latest
// change (auth.Service.MayUndo). Whether that change can be taken back is
// then the tree's answer.
func (s *Server) ruleUndo(c *call) error {
	in, _ := c.in.(*undoInput)
	if in == nil {
		return auth.ErrForbidden
	}
	if in.Seq < 0 {
		return invalidField("seq")
	}
	return s.auth.MayUndo(c.id, s.changes(), in.Seq)
}
