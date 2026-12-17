package httpd

import (
	"net/http"
	"testing"
	"time"

	"familytree/internal/auth"
	"familytree/internal/media/mediatest"
	"familytree/internal/store"
	"familytree/internal/tree"
)

// A HEAD request on a download that does all its work in the handler (an
// export, a snapshot) is refused before anything runs: no export is built,
// nothing is audited.
func TestHeadOnHeavyDownloadsIsRefused(t *testing.T) {
	s := newSite(t, envOptions{})
	before := len(s.audit())
	for _, path := range []string{"/api/admin/export?format=zip", "/api/admin/export?format=ged", "/api/admin/snapshots/whatever.ged.gz"} {
		s.admin.call(http.MethodHead, path, nil).refused(http.StatusNotFound, CodeNotFound)
	}
	if n := len(s.audit()); n != before {
		t.Errorf("HEAD wrote %d audit entries", n-before)
	}
	if s.audited(auditEventExport, auth.OutcomeOK) {
		t.Error("an export was built for a HEAD request")
	}
	s.admin.get("/api/admin/export?format=ged").ok()
}

// One account cannot fill the photo storage with photos nobody was given:
// after maxUnattachedPhotos of them the uploads without a person are
// refused, attaching one makes room, and so does the window passing. The
// administrator's sweep moves them all to the trash.
func TestUnattachedUploadsAreCapped(t *testing.T) {
	s := newSite(t, envOptions{limits: auth.Limits{Upload: auth.Rate{Burst: 100, Every: time.Minute}}})
	var ids []string
	for i := range maxUnattachedPhotos {
		ids = append(ids, s.reka.uploaded("/api/media/upload", mediatest.JPEG(mediatest.Quadrants(16+i, 16)), "image/jpeg").Photo.ID)
	}
	next := mediatest.JPEG(mediatest.Quadrants(60, 16))
	s.reka.upload("/api/media/upload", next, "image/jpeg").refused(http.StatusConflict, CodePhotoUnattached)
	// With a person too: the cap is checked before anything is read.
	s.reka.upload("/api/media/upload?person="+s.personWithoutPhoto(), next, "image/jpeg").refused(http.StatusConflict, CodePhotoUnattached)
	// Somebody else is not held up.
	s.bence.uploaded("/api/media/upload", next, "image/jpeg")

	// Attaching one makes room for one.
	s.reka.changed("/api/people/"+s.personWithoutPhoto()+"/photos", map[string]any{"photo": ids[0]})
	s.reka.uploaded("/api/media/upload", next, "image/jpeg")
	s.reka.upload("/api/media/upload", mediatest.JPEG(mediatest.Quadrants(61, 16)), "image/jpeg").refused(http.StatusConflict, CodePhotoUnattached)

	// The window passes (the housekeeping has had them by then).
	s.clock.Add(unattachedWindow)
	s.reka.uploaded("/api/media/upload", mediatest.JPEG(mediatest.Quadrants(61, 16)), "image/jpeg")

	// The administrator moves every unattached photo to the trash now.
	var rep tree.SweepReport
	s.reka.post("/api/admin/media/sweep", map[string]any{}).refused(http.StatusForbidden, CodeForbidden)
	s.admin.unlock(adminPassword) // the admin window has closed meanwhile
	s.admin.post("/api/admin/media/sweep", map[string]any{}).ok().into(&rep)
	if len(rep.Trashed) != maxUnattachedPhotos+1 || rep.Pending != 0 {
		t.Errorf("sweep: %d trashed, %d pending", len(rep.Trashed), rep.Pending)
	}
	if !s.fileIn(store.DirMedia, ids[0]) || s.fileIn(store.DirMedia, ids[1]) || !s.fileIn(store.DirTrash, ids[1]) {
		t.Error("the sweep moved the wrong photos")
	}
	if !s.audited(auditEventSweep, auth.OutcomeOK) {
		t.Error("the sweep is not in the audit log")
	}
	s.reka.uploaded("/api/media/upload", mediatest.JPEG(mediatest.Quadrants(62, 16)), "image/jpeg")
}
