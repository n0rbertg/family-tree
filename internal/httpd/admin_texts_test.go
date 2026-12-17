package httpd

import (
	"testing"

	"familytree/internal/auth"
	"familytree/internal/i18n"
)

// TestAdminTexts: every warning code of GET /api/admin/status and every kind
// of notice has its own sentence in both catalogues, so that the admin area
// (web/src/lib/admin/words.ts) never shows a code. The frontend's test checks
// its own lists against the same keys; this one checks the server's.
func TestAdminTexts(t *testing.T) {
	cats, err := i18n.Load()
	if err != nil {
		t.Fatal(err)
	}
	alerts := []string{
		alertNeedsAdmin, alertBackupOverdue, alertBackupFailed, alertOffsiteFailing,
		alertJournal, alertAccounts, alertUnsaved, alertStorage, alertPendingMedia,
		alertSnapshots,
	}
	kinds := []string{
		auth.NoticeNewDevice, auth.NoticeDeviceLimit, auth.NoticePasswordSet,
		auth.NoticeWrongPassword, auth.NoticeUnrecorded,
	}
	var keys []string
	for _, code := range alerts {
		keys = append(keys, "admin.alert."+code)
	}
	for _, kind := range kinds {
		keys = append(keys, "admin.notice."+kind)
	}
	for _, lang := range i18n.Langs() {
		for _, key := range keys {
			if cats[lang][key] == "" {
				t.Errorf("%s: no text for %s", lang, key)
			}
		}
	}
}
