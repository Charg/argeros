package hosts

import (
	"context"
	"database/sql"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/go-webauthn/webauthn/protocol"
)

func (ts *testSite) enroll(name, email string) string {
	ts.t.Helper()
	token, err := ts.hosts.Enroll(context.Background(), name, email)
	if err != nil {
		ts.t.Fatal(err)
	}
	return token
}

func (ts *testSite) count(query string, args ...any) int {
	ts.t.Helper()
	var n int
	if err := ts.hosts.db.QueryRow(query, args...).Scan(&n); err != nil {
		ts.t.Fatal(err)
	}
	return n
}

// beginCreate posts to a registration begin URL and returns the options.
func (b *browser) beginCreate(begin string) protocol.CredentialCreation {
	b.site.t.Helper()
	var options protocol.CredentialCreation
	b.do(http.MethodPost, begin, nil).decode(b.site.t, &options)
	return options
}

func TestEnrolment(t *testing.T) {
	ts := newTestSite(t)
	token := ts.enroll("Grace", "grace@example.com")
	link := "/hosts/enroll/" + token
	b := ts.browser()

	page := b.do(http.MethodGet, link, nil)
	if page.StatusCode != http.StatusOK || !strings.Contains(page.body, "Welcome, Grace") ||
		!strings.Contains(page.body, `data-begin="`+link+`/begin"`) {
		t.Fatalf("enrolment page: %s\n%s", page.Status, page.body)
	}

	a := newAuthenticator(t, origin)
	options := b.beginCreate(link + "/begin")
	if sel := options.Response.AuthenticatorSelection; sel.ResidentKey != protocol.ResidentKeyRequirementRequired ||
		sel.UserVerification != protocol.VerificationRequired {
		t.Errorf("authenticator selection %+v: want a discoverable, user-verified passkey", sel)
	}
	// A second tab asks too, and tries to use the link after the first has.
	other := ts.browser()
	otherOptions := other.beginCreate(link + "/begin")

	var done struct{ Redirect string }
	b.do(http.MethodPost, link+"/finish", a.create(options)).decode(t, &done)
	if done.Redirect != "/hosts/settings" {
		t.Errorf("redirect %q", done.Redirect)
	}
	if n := ts.count(`SELECT count(*) FROM hosts_credentials`); n != 1 {
		t.Errorf("%d credentials, want 1", n)
	}
	if res := b.do(http.MethodGet, "/hosts/settings", nil); res.StatusCode != http.StatusOK || !strings.Contains(res.body, "grace@example.com") {
		t.Errorf("signed in after enrolling: %s\n%s", res.Status, res.body)
	}
	// The new passkey signs in.
	if res := ts.browser().signIn(a, ""); res.StatusCode != http.StatusOK {
		t.Errorf("sign in with the enrolled passkey: %s %s", res.Status, res.body)
	}

	// The link is used up.
	if res := other.do(http.MethodPost, link+"/finish", newAuthenticator(t, origin).create(otherOptions)); res.StatusCode != http.StatusUnauthorized {
		t.Errorf("second finish on a used link: %s", res.Status)
	}
	if res := other.do(http.MethodGet, link, nil); res.StatusCode != http.StatusGone {
		t.Errorf("used link's page: %s", res.Status)
	}
	if res := other.do(http.MethodPost, link+"/begin", nil); res.StatusCode != http.StatusUnauthorized {
		t.Errorf("used link's begin: %s", res.Status)
	}
	if n := ts.count(`SELECT count(*) FROM hosts_credentials`); n != 1 {
		t.Errorf("%d credentials, want 1", n)
	}
	if res := other.do(http.MethodGet, "/hosts/settings", nil); res.StatusCode != http.StatusSeeOther {
		t.Errorf("second tab signed in: %s", res.Status)
	}
}

func TestEnrolmentExpires(t *testing.T) {
	ts := newTestSite(t)
	link := "/hosts/enroll/" + ts.enroll("Chris", "chris@example.com")
	b := ts.browser()

	// Begun in the link's last minute, finished (well inside the prompt's own time) after it.
	ts.clock = ts.clock.Add(EnrolmentLifetime - time.Minute)
	options := b.beginCreate(link + "/begin")
	ts.clock = ts.clock.Add(2 * time.Minute)
	if res := b.do(http.MethodPost, link+"/finish", newAuthenticator(t, origin).create(options)); res.StatusCode != http.StatusUnauthorized {
		t.Errorf("finish after expiry: %s", res.Status)
	}
	if res := b.do(http.MethodGet, "/hosts/settings", nil); res.StatusCode != http.StatusSeeOther {
		t.Errorf("signed in by an expired link: %s", res.Status)
	}
	if res := b.do(http.MethodGet, link, nil); res.StatusCode != http.StatusGone {
		t.Errorf("expired page: %s", res.Status)
	}
	if res := b.do(http.MethodPost, link+"/begin", nil); res.StatusCode != http.StatusUnauthorized {
		t.Errorf("expired begin: %s", res.Status)
	}
	if res := b.do(http.MethodGet, "/hosts/enroll/made-up", nil); res.StatusCode != http.StatusGone {
		t.Errorf("unknown link: %s", res.Status)
	}
	if n := ts.count(`SELECT count(*) FROM hosts_credentials`); n != 0 {
		t.Errorf("%d credentials, want 0", n)
	}
}

func TestEnrolAgain(t *testing.T) {
	ts := newTestSite(t)
	first := ts.enroll("Grace", "grace@example.com")
	second := ts.enroll("Grace A.", "Grace@Example.com")
	if n := ts.count(`SELECT count(*) FROM hosts_hosts`); n != 1 {
		t.Errorf("%d hosts, want 1", n)
	}
	b := ts.browser()
	if res := b.do(http.MethodGet, "/hosts/enroll/"+first, nil); res.StatusCode != http.StatusGone {
		t.Errorf("first link after a second: %s", res.Status)
	}
	if res := b.do(http.MethodGet, "/hosts/enroll/"+second, nil); res.StatusCode != http.StatusOK || !strings.Contains(res.body, "Grace A.") {
		t.Errorf("second link: %s", res.Status)
	}

	for _, bad := range [][2]string{{"", "x@example.com"}, {"X", "not an address"}, {"X", "X <x@example.com>"}} {
		if _, err := ts.hosts.Enroll(context.Background(), bad[0], bad[1]); err == nil {
			t.Errorf("Enroll(%q, %q) accepted", bad[0], bad[1])
		}
	}
}

func TestSettings(t *testing.T) {
	ts := newTestSite(t)
	phone := newAuthenticator(t, origin)
	ts.addHost("Grace", "grace@example.com", phone)
	laptop := newAuthenticator(t, origin)
	ts.addHost("Chris", "chris@example.com", laptop)
	b := ts.browser()

	if res := b.do(http.MethodGet, "/hosts/settings", nil); res.StatusCode != http.StatusSeeOther {
		t.Errorf("settings without a session: %s", res.Status)
	}
	if res := b.do(http.MethodPost, "/hosts/settings/passkeys/begin", nil); res.StatusCode != http.StatusUnauthorized {
		t.Errorf("add without a session: %s", res.Status)
	}
	ts.clock = ts.clock.Add(90 * time.Minute)
	b.signIn(phone, "")
	signedIn := ts.clock
	ts.clock = ts.clock.Add(time.Hour)
	phoneID := b64.EncodeToString(phone.credID)
	remove := func(id string) response { return b.do(http.MethodPost, "/hosts/settings/passkeys/"+id+"/remove", nil) }

	page := b.do(http.MethodGet, "/hosts/settings", nil)
	if page.StatusCode != http.StatusOK || strings.Contains(page.body, "/remove") {
		t.Errorf("settings with one passkey: %s\n%s", page.Status, page.body)
	}
	added, used := formatTime(sql.NullInt64{Int64: signedIn.Add(-90 * time.Minute).Unix(), Valid: true}),
		formatTime(sql.NullInt64{Int64: signedIn.Unix(), Valid: true})
	if want := "<td>" + added + "</td>\n<td>" + used + "</td>"; !strings.Contains(page.body, want) {
		t.Errorf("settings lack the passkey's dates %q:\n%s", want, page.body)
	}
	if res := remove(phoneID); res.StatusCode != http.StatusConflict {
		t.Errorf("removing the last passkey: %s", res.Status)
	}

	// Add a second passkey while signed in.
	tablet := newAuthenticator(t, origin)
	options := b.beginCreate("/hosts/settings/passkeys/begin")
	if len(options.Response.CredentialExcludeList) != 1 {
		t.Errorf("exclude list %v: want the phone's passkey", options.Response.CredentialExcludeList)
	}
	var done struct{ Redirect string }
	b.do(http.MethodPost, "/hosts/settings/passkeys/finish", tablet.create(options)).decode(t, &done)
	if done.Redirect != "/hosts/settings" {
		t.Errorf("redirect %q", done.Redirect)
	}
	// Another device (the one about to be lost) is signed in too.
	lost := ts.browser()
	if res := lost.signIn(tablet, ""); res.StatusCode != http.StatusOK {
		t.Errorf("sign in with the added passkey: %s", res.Status)
	}
	page = b.do(http.MethodGet, "/hosts/settings", nil)
	if strings.Count(page.body, "/remove") != 2 {
		t.Errorf("settings with two passkeys:\n%s", page.body)
	}

	// Another host's passkey isn't ours to remove.
	if res := remove(b64.EncodeToString(laptop.credID)); res.StatusCode != http.StatusNotFound {
		t.Errorf("removing another host's passkey: %s", res.Status)
	}
	if res := remove(phoneID); res.StatusCode != http.StatusSeeOther {
		t.Errorf("removing one of two: %s", res.Status)
	}
	if res := lost.do(http.MethodGet, "/hosts/settings", nil); res.StatusCode != http.StatusSeeOther {
		t.Errorf("other device after removing a passkey: %s", res.Status)
	}
	if res := b.do(http.MethodGet, "/hosts/settings", nil); res.StatusCode != http.StatusOK {
		t.Errorf("this device after removing a passkey: %s", res.Status)
	}
	if res := ts.browser().signIn(phone, ""); res.StatusCode != http.StatusUnauthorized {
		t.Errorf("sign in with the removed passkey: %s", res.Status)
	}
	if res := remove(b64.EncodeToString(tablet.credID)); res.StatusCode != http.StatusConflict {
		t.Errorf("removing the last passkey: %s", res.Status)
	}
	if n := ts.count(`SELECT count(*) FROM hosts_credentials WHERE host_id = (SELECT id FROM hosts_hosts WHERE name = 'Grace')`); n != 1 {
		t.Errorf("Grace has %d passkeys, want 1", n)
	}
}

func TestAddPasskeyRefusesOtherOrigin(t *testing.T) {
	ts := newTestSite(t)
	phone := newAuthenticator(t, origin)
	ts.addHost("Grace", "grace@example.com", phone)
	b := ts.browser()
	b.signIn(phone, "")
	options := b.beginCreate("/hosts/settings/passkeys/begin")
	evil := newAuthenticator(t, "https://evil.example")
	if res := b.do(http.MethodPost, "/hosts/settings/passkeys/finish", evil.create(options)); res.StatusCode != http.StatusUnauthorized {
		t.Errorf("finish from another origin: %s", res.Status)
	}
	if res := b.do(http.MethodPost, "/hosts/settings/passkeys/begin", nil, "Origin", "https://evil.example", "Sec-Fetch-Site", ""); res.StatusCode != http.StatusForbidden {
		t.Errorf("cross-origin begin: %s", res.Status)
	}
}

func TestEnrolAgainSignsOutOtherDevices(t *testing.T) {
	ts := newTestSite(t)
	lost := ts.browser()
	link := "/hosts/enroll/" + ts.enroll("Grace", "grace@example.com")
	lost.do(http.MethodPost, link+"/finish", newAuthenticator(t, origin).create(lost.beginCreate(link+"/begin")))
	if res := lost.do(http.MethodGet, "/hosts/settings", nil); res.StatusCode != http.StatusOK {
		t.Fatalf("enrolled device: %s", res.Status)
	}

	b := ts.browser()
	link = "/hosts/enroll/" + ts.enroll("Grace", "grace@example.com")
	b.do(http.MethodPost, link+"/finish", newAuthenticator(t, origin).create(b.beginCreate(link+"/begin")))
	if res := b.do(http.MethodGet, "/hosts/settings", nil); res.StatusCode != http.StatusOK {
		t.Errorf("re-enrolled device: %s", res.Status)
	}
	if res := lost.do(http.MethodGet, "/hosts/settings", nil); res.StatusCode != http.StatusSeeOther {
		t.Errorf("lost device after enrolling again: %s", res.Status)
	}
}

// A ceremony is finished only where it began: the same kind, the same link, the same host.
func TestCeremoniesStayBound(t *testing.T) {
	ts := newTestSite(t)
	phone := newAuthenticator(t, origin)
	grace := ts.addHost("Grace", "grace@example.com", phone)
	laptop := newAuthenticator(t, origin)
	ts.addHost("Chris", "chris@example.com", laptop)
	credentials := func() int {
		return ts.count(`SELECT count(*) FROM hosts_credentials WHERE host_id = ?`, grace.ID)
	}

	t.Run("enrolment finished as an added passkey", func(t *testing.T) {
		b := ts.browser()
		b.signIn(phone, "")
		link := "/hosts/enroll/" + ts.enroll("Grace", "grace@example.com")
		options := b.beginCreate(link + "/begin")
		if res := b.do(http.MethodPost, "/hosts/settings/passkeys/finish", newAuthenticator(t, origin).create(options)); res.StatusCode != http.StatusUnauthorized {
			t.Errorf("finish: %s", res.Status)
		}
		if n := credentials(); n != 1 {
			t.Errorf("Grace has %d passkeys, want 1", n)
		}
	})

	t.Run("enrolment begun on one link, finished on another", func(t *testing.T) {
		a := "/hosts/enroll/" + ts.enroll("Grace", "grace@example.com")
		other := "/hosts/enroll/" + ts.enroll("Milk", "milk@example.com")
		b := ts.browser()
		options := b.beginCreate(a + "/begin")
		if res := b.do(http.MethodPost, other+"/finish", newAuthenticator(t, origin).create(options)); res.StatusCode != http.StatusUnauthorized {
			t.Errorf("finish: %s", res.Status)
		}
		if n := credentials(); n != 1 {
			t.Errorf("Grace has %d passkeys, want 1", n)
		}
	})

	t.Run("passkey added by one host, finished by another", func(t *testing.T) {
		b := ts.browser()
		b.signIn(phone, "")
		options := b.beginCreate("/hosts/settings/passkeys/begin")
		hostsURL := &url.URL{Scheme: "https", Host: "argeros.net", Path: "/hosts/settings/passkeys/finish"}
		chris := ts.browser()
		chris.signIn(laptop, "")
		for _, c := range b.jar.Cookies(hostsURL) {
			if c.Name == ceremonyCookie {
				chris.jar.SetCookies(hostsURL, []*http.Cookie{{Name: c.Name, Value: c.Value, Path: "/hosts/"}})
			}
		}
		if res := chris.do(http.MethodPost, "/hosts/settings/passkeys/finish", newAuthenticator(t, origin).create(options)); res.StatusCode != http.StatusUnauthorized {
			t.Errorf("finish: %s", res.Status)
		}
		if n := credentials(); n != 1 {
			t.Errorf("Grace has %d passkeys, want 1", n)
		}
	})
}
