package audit

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Moccilabs/pacetion/internal/platform/event"
	"github.com/Moccilabs/pacetion/internal/platform/export"
)

// E16-REQ-01: the page and the CSV file say something about every type that is recorded.
func TestEveryAuditedKindHasASentence(t *testing.T) {
	t.Parallel()
	audited := map[string]bool{}
	for name, kind := range event.Kinds() {
		if !kind.Audited {
			continue
		}
		audited[name] = true
		if _, known := kinds[name]; !known {
			t.Errorf("%s is audited: add it to kinds in ee/audit/audit.go, to web/src/ee/audit-log-text.ts and to testdata/sentences.json", name)
		}
		for _, field := range strings.Fields(kind.Fields) {
			// The others are part of a sentence of their own, or stay in the raw values.
			if _, known := labels[field]; !known && !slices.Contains([]string{
				"email", "via", "archived_at", "method", "reason", "count", "project_count", "work_item_count", "failure",
			}, field) {
				t.Errorf("the field %s of %s has no label", field, name)
			}
		}
	}
	inFixture := map[string]bool{}
	for _, s := range sentences(t) {
		inFixture[s.Event] = true
	}
	for name := range kinds {
		if !audited[name] {
			t.Errorf("%s has a sentence, but is not audited", name)
		}
		if !inFixture[name] {
			t.Errorf("%s is not in testdata/sentences.json, which keeps the page and the CSV file alike", name)
		}
	}
}

type sentence struct {
	auditEntry
	Group          auditGroup
	Title, Details string
}

func sentences(t *testing.T) (all []sentence) {
	t.Helper()
	raw, err := os.ReadFile("testdata/sentences.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &all); err != nil {
		t.Fatal(err)
	}
	return all
}

func TestSentences(t *testing.T) {
	t.Parallel()
	for _, s := range sentences(t) {
		if got := titleOf(s.Event); got != s.Title {
			t.Errorf("%s is called %q, want %q", s.Event, got, s.Title)
		}
		if got := kinds[s.Event].group; got != s.Group {
			t.Errorf("%s belongs to %q, want %q", s.Event, got, s.Group)
		}
		if got := detailsOf(s.auditEntry); got != s.Details {
			t.Errorf("%s says\n%q, want\n%q", s.Event, got, s.Details)
		}
	}
}

func TestChangesAreInOrder(t *testing.T) {
	t.Parallel()
	changes, err := toChanges(string(event.LicenseInstalled),
		[]byte(`{"new_field":{"old":null,"new":1},"features":{"old":null,"new":["saml"]},"key":{"old":null,"new":null,"secret":true},"a_field":{"old":1,"new":2}}`))
	if err != nil {
		t.Fatal(err)
	}
	var order []string
	for _, c := range changes {
		order = append(order, c.Field)
	}
	if got := strings.Join(order, " "); got != "key features a_field new_field" {
		t.Errorf("order: %s", got)
	}
	if !changes[0].Secret || changes[1].Secret {
		t.Errorf("changes = %+v", changes)
	}
}

// E16-REQ-04
func TestCells(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, 12, 24, 15, 4, 5, 0, time.FixedZone("Jakarta", 7*3600))
	id := uuid.New()
	row, err := cells(auditEntry{
		ID: id, CreatedAt: at, Event: string(event.ProjectMemberAdded), Actor: &auditPerson{id, "=cmd|' /C calc'!A0"},
		Subject: auditSubject{Type: "person", ID: &id, Name: "+1", Email: "@x"}, Project: &auditProject{id, "-Web"}, Changes: []auditChange{},
	})
	if err != nil {
		t.Fatal(err)
	}
	var file strings.Builder
	out := export.NewCSV(&file, ',')
	if err := out.Write(row...); err != nil {
		t.Fatal(err)
	}
	if err := out.Flush(); err != nil {
		t.Fatal(err)
	}
	want := "\uFEFF2026-12-24T08:04:05Z,'=cmd|' /C calc'!A0,Project shared,'-Web with +1," + id.String() + ",project_member.added,'+1,'@x," + id.String() + ",'-Web," + id.String() + ",[]\r\n"
	if file.String() != want {
		t.Errorf("got  %q\nwant %q", file.String(), want)
	}
	if len(row) != len(columns) {
		t.Errorf("%d cells for %d columns", len(row), len(columns))
	}

	row, err = cells(auditEntry{Event: string(event.ProjectDeleted), CreatedAt: at, Changes: []auditChange{}})
	if err != nil || row[1] != export.Text(System) {
		t.Errorf("without a person, the row is %v (%v)", row, err)
	}
}
