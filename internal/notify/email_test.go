package notify

import (
	"fmt"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Moccilabs/pacetion/internal/platform/signedid"
)

func testLinks(t *testing.T) *Links {
	t.Helper()
	base, err := url.Parse("https://pacetion.example.com")
	if err != nil {
		t.Fatal(err)
	}
	signer, err := signedid.NewSigner(strings.Repeat("ab", 32))
	if err != nil {
		t.Fatal(err)
	}
	return NewLinks(signer, base)
}

func TestWords(t *testing.T) {
	t.Parallel()
	date := func(text string) *time.Time {
		day, err := time.Parse(time.DateOnly, text)
		if err != nil {
			t.Fatal(err)
		}
		return &day
	}
	for _, tc := range []struct {
		about        Unread
		lead, detail string
	}{
		{Unread{Kind: mention, Actor: "Maya", Comment: "Look"}, "Maya mentioned you", "Look"},
		{Unread{Kind: mention, Comment: "Look"}, "Someone mentioned you", "Look"},
		{Unread{Kind: mention, Actor: "Maya", PageID: &uuid.UUID{}}, "Maya mentioned you in a page", ""},
		{Unread{Kind: mention, Actor: "Maya", Described: true}, "Maya mentioned you in a description", ""},
		{Unread{Kind: comment, Actor: "Maya", Comment: "Look"}, "Maya commented", "Look"},
		{Unread{Kind: assignment, Actor: "Maya"}, "Maya assigned you", ""},
		{Unread{Kind: assignment, Actor: "Maya", DueDate: date("2027-01-04")}, "Maya assigned you", "Due 4 Jan 2027"},
		{Unread{Kind: status, Actor: "Maya", From: "Backlog", To: "Working on"}, "Maya changed status", "Backlog → Working on"},
		{Unread{Kind: status, Actor: "Maya", From: "Backlog", To: "Backlog"}, "Maya changed status", "Back to Backlog"},
		{Unread{Kind: status, Actor: "Maya", From: "Backlog", To: "Completed", Completed: true}, "Maya completed", "Marked as done"},
		{Unread{Kind: status, Actor: "Maya"}, "Maya changed status", ""},
		{Unread{Kind: dueDate, DueDate: date("2026-11-25")}, "Due tomorrow", ""},
		{Unread{Kind: dueDate, DueDate: date("2026-11-24")}, "Due today", ""},
		{Unread{Kind: dueDate, DueDate: date("2026-11-28")}, "Due 28 Nov", ""},
		{Unread{Kind: cycleEnds, DueDate: date("2026-11-25"), Open: 2}, "Cycle ends tomorrow", "You have 2 open work items in it"},
		{Unread{Kind: cycleEnds, DueDate: date("2026-11-24"), Open: 1}, "Cycle ends today", "You have 1 open work item in it"},
	} {
		if lead, detail := words(tc.about, *date("2026-11-24")); lead != tc.lead || detail != tc.detail {
			t.Errorf("%+v: %q, %q, want %q, %q", tc.about, lead, detail, tc.lead, tc.detail)
		}
	}
}

// E04-REQ-12: an email shows 20 notifications and counts the others.
func TestLongEmail(t *testing.T) {
	t.Parallel()
	l := &letter{To: "jon@company.com", Workspace: "Acme", Slug: "acme", links: testLinks(t), target: unsubscribeTarget{Kinds: []string{mention}}}
	for n := range maxListed + 3 {
		id := uuid.New()
		l.Waiting = append(l.Waiting, Waiting{ID: id, Kind: mention})
		if n < maxListed {
			l.Listed = append(l.Listed, Unread{ID: id, Kind: mention, InApp: true, Actor: "Maya", Code: fmt.Sprintf("WEB-%d", n), Title: "First"})
		}
	}
	m, err := l.message()
	if err != nil {
		t.Fatal(err)
	}
	if m.Subject != "23 unread notifications in Acme" {
		t.Errorf("subject %q", m.Subject)
	}
	for name, body := range map[string]string{"text": m.Text, "HTML": m.HTML} {
		if n := strings.Count(body, "Maya mentioned you"); n != maxListed || !strings.Contains(body, "and 3 more") {
			t.Errorf("the %s shows %d notifications, and says how many more: %v", name, n, strings.Contains(body, "and 3 more"))
		}
	}
	// Nothing in it is loaded from anywhere, so nobody learns that it was opened.
	for _, tag := range []string{"<img", "src=", "url(", "<link", "@import", "<script"} {
		if strings.Contains(m.HTML, tag) {
			t.Errorf("the email contains %s", tag)
		}
	}
	again, err := l.message()
	if err != nil || again.ID != m.ID || m.ID == "" {
		t.Errorf("the same email has the IDs %q and %q (%v)", m.ID, again.ID, err)
	}
	l.Waiting[0].At = time.Now()
	if other, err := l.message(); err != nil || other.ID == m.ID {
		t.Errorf("another email has the same ID %q (%v)", other.ID, err)
	}
}

// E04-REQ-13
func TestUnsubscribeToken(t *testing.T) {
	t.Parallel()
	links := testLinks(t)
	target := unsubscribeTarget{WorkspaceID: uuid.New(), UserID: uuid.New(), Kinds: []string{mention, dueDate}}
	token := links.token(target)
	if got, ok := links.parse(token); !ok || got.WorkspaceID != target.WorkspaceID || got.UserID != target.UserID || strings.Join(got.Kinds, ",") != "mention,due_date" {
		t.Errorf("parse(%q) = %+v, %v", token, got, ok)
	}
	_, signed, _ := strings.Cut(token, ".")
	for _, bad := range []string{"", ".", signed, "mention." + signed, "mention,due_date,status." + signed, token + "x", token[1:]} {
		if got, ok := links.parse(bad); ok {
			t.Errorf("parse(%q) = %+v", bad, got)
		}
	}
}
