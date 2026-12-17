package auth

import "strings"

// maxUserAgent is how much of a User-Agent header is looked at.
const maxUserAgent = 512

// Words a device label is made of. Nothing else of the User-Agent header,
// which the client can fill with anything, is kept, stored or logged.
var (
	uaSystems = []struct{ mark, name string }{
		{"iPhone", "iPhone"},
		{"iPad", "iPad"},
		{"Android", "Android"},
		{"CrOS", "ChromeOS"},
		{"Windows", "Windows"},
		{"Macintosh", "Mac"},
		{"Mac OS X", "Mac"},
		{"Linux", "Linux"},
		{"X11", "Linux"},
	}
	// The order matters: every browser built on Chrome also says "Chrome"
	// and "Safari", and the browsers inside apps say all of it.
	uaBrowsers = []struct{ mark, name string }{
		{"MessengerForiOS", "Messenger"},
		{"FB_IAB/MESSENGER", "Messenger"},
		{"FB_IAB/Orca", "Messenger"},
		{"Instagram", "Instagram"},
		{"FBAN/", "Facebook"},
		{"FBAV/", "Facebook"},
		{"FB_IAB/", "Facebook"},
		{"Viber", "Viber"},
		{"WhatsApp", "WhatsApp"},
		{"EdgA/", "Edge"},
		{"EdgiOS/", "Edge"},
		{"Edg/", "Edge"},
		{"OPR/", "Opera"},
		{"OPT/", "Opera"},
		{"SamsungBrowser/", "Samsung Internet"},
		{"FxiOS/", "Firefox"},
		{"Firefox/", "Firefox"},
		{"; wv)", "WebView"},
		{"CriOS/", "Chrome"},
		{"Chromium/", "Chrome"},
		{"Chrome/", "Chrome"},
		{"Safari/", "Safari"},
	}
)

// DeviceLabel turns a User-Agent header into a short label for the device
// list and the administrators' notices: browser and system, for example
// "Chrome · Windows", "Safari · iPhone" or "Messenger · Android" (a link
// opened inside an app). It is made only of the fixed words above, which
// need no translation; when nothing is recognised it is empty and the page
// says "unknown device" in its own language. It identifies nothing: two
// phones of a kind have the same label.
func DeviceLabel(userAgent string) string {
	if len(userAgent) > maxUserAgent {
		userAgent = userAgent[:maxUserAgent]
	}
	system, browser := "", ""
	for _, s := range uaSystems {
		if strings.Contains(userAgent, s.mark) {
			system = s.name
			break
		}
	}
	for _, b := range uaBrowsers {
		if strings.Contains(userAgent, b.mark) {
			browser = b.name
			break
		}
	}
	switch {
	case browser != "" && system != "":
		return browser + " · " + system
	case browser != "":
		return browser
	}
	return system
}
