package events

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"
)

// decide posts a host's decision on request id.
func (ts *testSite) decide(host string, id int64, action string) response {
	ts.t.Helper()
	return ts.form(host, "/events/admin/requests/"+strconv.FormatInt(id, 10)+"/decide",
		url.Values{"action": {action}, "back": {"inbox"}}, "")
}

func (ts *testSite) request(eventID int64, email string) Request {
	ts.t.Helper()
	for _, q := range ts.requests(eventID) {
		if q.Email == email {
			return q
		}
	}
	ts.t.Fatalf("no request from %s", email)
	return Request{}
}

func TestDecisionsAreForTheEventsHosts(t *testing.T) {
	ts := newTestSite(t)
	h := ts.hosts
	graces := ts.create(draft("Bowling", testNow.Add(72*time.Hour), h.Grace))
	shared := ts.create(draft("Picnic", testNow.Add(96*time.Hour), h.Chris, h.Grace))
	ts.confirmRequest(graces, "Sam Quill", "sam@quill.example", TagAlong, true)
	ts.confirmRequest(shared, "Pat Ruse", "pat@ruse.example", TagAlong, true)
	ts.confirmRequest(shared, "Uma Vale", "uma@vale.example", TagAlong, false)
	sam := ts.request(graces, "sam@quill.example")

	// Signed out: nothing.
	for _, action := range []string{"approve", "decline", "trust"} {
		if res := ts.decide("", sam.ID, action); res.StatusCode != http.StatusUnauthorized {
			t.Errorf("%s signed out: %s", action, res.Status)
		}
	}
	if res := ts.form("", "/events/admin/trusted", url.Values{"name": {"Eve"}, "email": {"eve@x.example"}}, ""); res.StatusCode != http.StatusUnauthorized {
		t.Errorf("trusting signed out: %s", res.Status)
	}
	for _, path := range []string{"/events/admin/requests", "/events/admin/trusted"} {
		if res := ts.get("", path); res.StatusCode != http.StatusSeeOther || !strings.HasPrefix(res.Header.Get("Location"), "/hosts/login") {
			t.Errorf("GET %s signed out: %s", path, res.Status)
		}
	}
	// Chris doesn't host Bowling.
	for _, action := range []string{"approve", "decline", "trust"} {
		if res := ts.decide("chris", sam.ID, action); res.StatusCode != http.StatusForbidden {
			t.Errorf("%s by a host who isn't the event's: %s", action, res.Status)
		}
	}
	if q := ts.request(graces, "sam@quill.example"); q.Status != Pending {
		t.Errorf("changed by another host: %+v", q)
	}
	if trusted, _ := ts.repo.TrustedFriends(context.Background()); len(trusted) != 0 {
		t.Errorf("trusted by another host: %+v", trusted)
	}
	if body := ts.get("chris", "/events/admin/requests").body; strings.Contains(body, "Sam Quill") || !strings.Contains(body, "Pat Ruse") {
		t.Errorf("Chris's inbox:\n%s", body)
	}
	// Either host of a shared event can act, and the other sees who did.
	if res := ts.decide("chris", ts.request(shared, "pat@ruse.example").ID, "approve"); res.StatusCode != http.StatusSeeOther {
		t.Fatalf("Chris approves: %s\n%s", res.Status, res.body)
	}
	if res := ts.decide("grace", ts.request(shared, "uma@vale.example").ID, "decline"); res.StatusCode != http.StatusSeeOther {
		t.Fatalf("Grace declines: %s\n%s", res.Status, res.body)
	}
	page := ts.get("grace", "/events/admin/"+strconv.FormatInt(shared, 10))
	inOrder(t, page.body, "Who asked", "Pat Ruse", "pat@ruse.example", "approved by Chris", "Uma Vale", "Declined by Grace")
	inOrder(t, ts.get("grace", "/events/admin/requests").body, "Sam Quill", "sam@quill.example", "Bowling", "Approve", "Approve &amp; trust", "Decline")
}

func TestApproveAndDecline(t *testing.T) {
	ts := newTestSite(t)
	id := ts.create(draft("Bowling", testNow.Add(72*time.Hour), ts.hosts.Grace))
	path := "/events/" + strconv.FormatInt(id, 10)
	samManage := ts.confirmRequest(id, "Sam Quill", "sam@quill.example", TagAlong, true)
	patManage := ts.confirmRequest(id, "Pat Ruse", "pat@ruse.example", TagAlong, true)

	// Hosts are told of each new tag-along, with a link to the inbox.
	notices := ts.mail.to("grace@example.com")
	if len(notices) != 2 || !strings.Contains(notices[0].Subject, "Sam Quill would like to tag along to Bowling") ||
		!strings.Contains(notices[0].Text, origin+"/events/admin/requests") {
		t.Fatalf("host notices %+v", notices)
	}
	if len(ts.mail.to("chris@example.com")) != 0 {
		t.Error("Chris, who doesn't host it, was told")
	}

	if res := ts.decide("grace", ts.request(id, "sam@quill.example").ID, "approve"); res.StatusCode != http.StatusSeeOther || res.Header.Get("Location") != "/events/admin/requests" {
		t.Fatalf("approve: %s %s", res.Status, res.Header.Get("Location"))
	}
	if q := ts.request(id, "sam@quill.example"); q.Status != Approved || q.DecidedBy != ts.hosts.Grace {
		t.Errorf("approved %+v", q)
	}
	if body := ts.get("", path).body; !strings.Contains(body, tile("S")) || !strings.Contains(body, "1 tagging along") {
		t.Error("an approved public tag-along has no initial")
	}
	if body := ts.get("", samManage).body; !strings.Contains(body, "You&#39;re tagging along!") {
		t.Errorf("approved manage page:\n%s", body)
	}

	sent := ts.mail.count()
	if res := ts.decide("grace", ts.request(id, "pat@ruse.example").ID, "decline"); res.StatusCode != http.StatusSeeOther {
		t.Fatalf("decline: %s", res.Status)
	}
	if ts.mail.count() != sent {
		t.Error("declining sent an email")
	}
	if q := ts.request(id, "pat@ruse.example"); q.Status != Declined {
		t.Errorf("declined %+v", q)
	}
	if body := ts.get("", patManage).body; !strings.Contains(body, "Waiting for Grace to confirm.") {
		t.Errorf("declined manage page:\n%s", body)
	}
	if strings.Contains(ts.get("", path).body, tile("P")) {
		t.Error("a declined tag-along shows")
	}
	if inbox := ts.get("grace", "/events/admin/requests").body; strings.Contains(inbox, "Pat Ruse") || strings.Contains(inbox, "Sam Quill") {
		t.Error("decided requests are still in the inbox")
	}
	// Approving an interested request makes no sense.
	ts.confirmRequest(id, "Uma Vale", "uma@vale.example", Interested, true)
	if res := ts.decide("grace", ts.request(id, "uma@vale.example").ID, "approve"); res.StatusCode != http.StatusBadRequest {
		t.Errorf("approving an interested request: %s", res.Status)
	}
}

func TestTrustedFriends(t *testing.T) {
	ts := newTestSite(t)
	h := ts.hosts
	id := ts.create(draft("Picnic", testNow.Add(72*time.Hour), h.Chris, h.Grace))

	if res := ts.form("chris", "/events/admin/trusted", url.Values{"name": {"Sam Quill"}, "email": {"Sam@Quill.example"}}, ""); res.StatusCode != http.StatusSeeOther {
		t.Fatalf("trust: %s\n%s", res.Status, res.body)
	}
	if body := ts.get("grace", "/events/admin/trusted").body; !strings.Contains(body, "sam@quill.example") || !strings.Contains(body, "Added by Chris") {
		t.Errorf("trusted list:\n%s", body)
	}

	ts.confirmRequest(id, "Sam Quill", "sam@quill.example", TagAlong, true)
	if q := ts.request(id, "sam@quill.example"); q.Status != Approved || q.DecidedBy != 0 {
		t.Errorf("a trusted friend's tag-along: %+v", q)
	}
	for _, host := range []string{"chris@example.com", "grace@example.com"} {
		msgs := ts.mail.to(host)
		if len(msgs) != 1 || msgs[0].Subject != "Sam Quill is tagging along to Picnic" {
			t.Errorf("notices to %s: %+v", host, msgs)
		}
	}
	if !strings.Contains(ts.get("chris", "/events/admin/"+strconv.FormatInt(id, 10)).body, "approved automatically") {
		t.Error("the event's page doesn't say it was automatic")
	}

	// Approve & trust adds the friend.
	ts.confirmRequest(id, "Pat Ruse", "pat@ruse.example", TagAlong, false)
	if res := ts.decide("grace", ts.request(id, "pat@ruse.example").ID, "trust"); res.StatusCode != http.StatusSeeOther {
		t.Fatalf("approve & trust: %s", res.Status)
	}
	if q := ts.request(id, "pat@ruse.example"); q.Status != Approved {
		t.Errorf("approved & trusted %+v", q)
	}
	trusted, _ := ts.repo.TrustedFriends(context.Background())
	if len(trusted) != 2 || trusted[0].Email != "pat@ruse.example" || trusted[0].AddedBy != "Grace" {
		t.Errorf("trusted %+v", trusted)
	}

	// Removed, they wait like anyone.
	if res := ts.form("grace", "/events/admin/trusted/remove", url.Values{"email": {"sam@quill.example"}}, ""); res.StatusCode != http.StatusSeeOther {
		t.Fatalf("remove: %s", res.Status)
	}
	other := ts.create(draft("Bowling", testNow.Add(96*time.Hour), h.Grace))
	ts.confirmRequest(other, "Sam Quill", "sam@quill.example", TagAlong, true)
	if q := ts.request(other, "sam@quill.example"); q.Status != Pending {
		t.Errorf("an untrusted friend's tag-along: %+v", q)
	}
}

func TestCapacity(t *testing.T) {
	ts := newTestSite(t)
	d := draft("Bowling", testNow.Add(72*time.Hour), ts.hosts.Grace)
	d.Capacity = 1
	id := ts.create(d)
	ts.confirmRequest(id, "Sam Quill", "sam@quill.example", TagAlong, true)
	ts.confirmRequest(id, "Pat Ruse", "pat@ruse.example", TagAlong, true)
	ts.confirmRequest(id, "Uma Vale", "uma@vale.example", Interested, true) // interested take no place
	if res := ts.decide("grace", ts.request(id, "sam@quill.example").ID, "approve"); res.StatusCode != http.StatusSeeOther {
		t.Fatalf("first approval: %s", res.Status)
	}
	res := ts.decide("grace", ts.request(id, "pat@ruse.example").ID, "approve")
	if res.StatusCode != http.StatusConflict || !strings.Contains(res.body, "Bowling is full") {
		t.Errorf("approval past capacity: %s\n%s", res.Status, res.body)
	}
	if q := ts.request(id, "pat@ruse.example"); q.Status != Pending {
		t.Errorf("approved past capacity: %+v", q)
	}
	// A trusted friend waits too when it's full.
	if err := ts.repo.Trust(context.Background(), "kit@ode.example", "Kit", ts.hosts.Grace, testNow); err != nil {
		t.Fatal(err)
	}
	ts.confirmRequest(id, "Kit Ode", "kit@ode.example", TagAlong, true)
	if q := ts.request(id, "kit@ode.example"); q.Status != Pending {
		t.Errorf("a trusted friend past capacity: %+v", q)
	}
}
