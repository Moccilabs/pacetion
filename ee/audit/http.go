package audit

import (
	"context"
	"log/slog"
	"mime"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"

	"github.com/Moccilabs/pacetion/internal/entitlement"
	"github.com/Moccilabs/pacetion/internal/platform/authz"
	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
)

// systemRef stands for Pacetion itself where the ID of a person is expected.
const systemRef = "pacetion"

// FilterInput has a name that is exported because Huma leaves embedded structs out otherwise.
type FilterInput struct {
	Slug   string       `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
	People []string     `query:"person" nullable:"false" maxItems:"100" doc:"The ID of who did it. Several stand with commas between them. pacetion stands for what nobody did, but Pacetion itself."`
	Groups []auditGroup `query:"group" nullable:"false" maxItems:"100" enum:"members,invites,project_access,security,workspace_settings,integrations,saml,license,exports,archive" doc:"What it is about. Several stand with commas between them."`
	Days   int          `query:"days" minimum:"0" maximum:"36500" doc:"Only the last days, and all time without it."`
}

func (in FilterInput) filter() (filter, error) {
	people, system, err := peopleOf(in.People)
	return filter{people: people, system: system, groups: in.Groups, days: in.Days}, err
}

func peopleOf(refs []string) (people []uuid.UUID, system bool, err error) {
	for _, ref := range refs {
		if ref == systemRef {
			system = true
			continue
		}
		id, err := uuid.Parse(ref)
		if err != nil {
			return nil, false, huma.Error422UnprocessableEntity("Check the filter.",
				&huma.ErrorDetail{Location: "query.person", Message: "expected the ID of a person, or pacetion"})
		}
		people = append(people, id)
	}
	return people, system, nil
}

type listInput struct {
	FilterInput
	Cursor string `query:"cursor" maxLength:"100" doc:"The next_cursor of the page before."`
	Limit  int    `query:"limit" minimum:"1" maximum:"100" default:"50"`
}

type listOutput struct {
	Body auditLogBody
}

type auditLogBody struct {
	Items          []auditEntry     `json:"items" nullable:"false"`
	NextCursor     string           `json:"next_cursor,omitempty" doc:"Missing on the last page."`
	RecordingSince time.Time        `json:"recording_since" doc:"When this installation got its first license with the audit log. There are no entries from before."`
	Empty          bool             `json:"empty" doc:"Whether nothing has been recorded in this workspace yet, whatever the filter."`
	License        auditLicenseBody `json:"license"`
}

type auditLicenseBody struct {
	State   entitlement.State `json:"state" enum:"active,ended" doc:"ended: everything here goes on as before. In the cloud this is about the plan of the workspace."`
	EndedAt *time.Time        `json:"ended_at,omitempty" doc:"Missing if the license is valid, but has no audit log."`
}

type peopleInput struct {
	Slug   string   `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
	IDs    []string `query:"id" nullable:"false" maxItems:"100" doc:"Only these, in the form that list-audit-log takes. Several stand with commas between them."`
	Search string   `query:"search" maxLength:"200" doc:"Finds names that people have now or had before."`
	Limit  int      `query:"limit" minimum:"1" maximum:"100" default:"50"`
}

type peopleOutput struct {
	Body auditPeopleBody
}

type auditPeopleBody struct {
	Items []auditPersonBody `json:"items" nullable:"false"`
}

type auditPersonBody struct {
	Ref  string `json:"ref" doc:"The ID of the person, or pacetion. This is what the filter takes."`
	Name string `json:"name" doc:"The name in the latest entry."`
}

// Register adds the operations. members is a group from workspace.Service.MemberGroup.
func (s *Service) Register(members huma.API) {
	readers := huma.NewGroup(members)
	readers.UseMiddleware(func(ctx huma.Context, next func(huma.Context)) {
		// Before the license is asked, because it is nothing to a member.
		actor := httpapi.CurrentActor(ctx.Context())
		if !authz.Can(actor, authz.AuditLogView, authz.Resource{WorkspaceID: actor.WorkspaceID}) {
			httpapi.Forbidden().Answer(ctx)
			return
		}
		next(ctx)
	})
	log := s.paid.ToUse(readers, entitlement.AuditLog)
	tags := []string{"Audit log"}

	huma.Register(log, huma.Operation{
		OperationID: "list-audit-log", Method: http.MethodGet, Path: "/audit-log", Tags: tags,
		Summary: "List the entries of the audit log",
		Description: "For owners and admins. Who changed access, settings and security, the newest first. Names are those from the time of the entry. " +
			"Nobody can change or delete an entry. After the end of the license, recording and reading go on.",
		Errors: []int{http.StatusBadRequest, http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *listInput) (*listOutput, error) {
		cursor, err := httpapi.DecodeCursor(in.Cursor)
		if err != nil {
			return nil, err
		}
		f, err := in.filter()
		if err != nil {
			return nil, err
		}
		page, err := s.list(ctx, httpapi.CurrentActor(ctx).WorkspaceID, f, cursor, in.Limit)
		if err != nil {
			return nil, err
		}
		body := auditLogBody{
			Items: page.entries, RecordingSince: page.since.UTC(), Empty: page.empty, License: auditLicenseBody{State: page.state, EndedAt: page.ended},
		}
		if page.more {
			body.NextCursor = httpapi.EncodeCursor(page.entries[len(page.entries)-1].ID)
		}
		return &listOutput{Body: body}, nil
	})

	huma.Register(log, huma.Operation{
		OperationID: "list-audit-log-people", Method: http.MethodGet, Path: "/audit-log/people", Tags: tags,
		Summary:     "List who is in the audit log",
		Description: "For owners and admins. Everyone who did something that is in the log, also people who have left.",
		Errors:      []int{http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *peopleInput) (*peopleOutput, error) {
		people, system, err := peopleOf(in.IDs)
		if err != nil {
			return nil, err
		}
		rows, err := s.listPeople(ctx, httpapi.CurrentActor(ctx).WorkspaceID, filter{people: people, system: system}, in.Search, in.Limit)
		if err != nil {
			return nil, err
		}
		body := auditPeopleBody{Items: make([]auditPersonBody, len(rows))}
		for n, row := range rows {
			body.Items[n] = auditPersonBody{Ref: systemRef, Name: row.Name}
			if row.ActorID != nil {
				body.Items[n].Ref = row.ActorID.String()
			}
		}
		return &peopleOutput{Body: body}, nil
	})

	huma.Register(log, huma.Operation{
		OperationID: "export-audit-log", Method: http.MethodGet, Path: "/audit-log/export", Tags: tags,
		Summary: "Download the audit log",
		Description: "For owners and admins. A CSV file with all entries that match the filter, the newest first. Times are in UTC. Values that a " +
			"spreadsheet would run as a formula start with an apostrophe.",
		Errors: []int{http.StatusUnprocessableEntity},
		Responses: map[string]*huma.Response{"200": {
			Description: "The file", Content: map[string]*huma.MediaType{"text/csv": {Schema: &huma.Schema{Type: huma.TypeString, Format: "binary"}}},
		}},
	}, func(ctx context.Context, in *FilterInput) (*huma.StreamResponse, error) {
		f, err := in.filter()
		if err != nil {
			return nil, err
		}
		workspaceID := httpapi.CurrentActor(ctx).WorkspaceID
		// While an error can still be the answer.
		first, err := s.readPage(ctx, workspaceID, f, position{})
		if err != nil {
			return nil, err
		}
		name := in.Slug + "-audit-log-" + time.Now().UTC().Format("20060102") + ".csv"
		return &huma.StreamResponse{Body: func(ctx huma.Context) {
			ctx.SetHeader("Content-Type", "text/csv; charset=utf-8")
			ctx.SetHeader("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
			ctx.SetHeader("X-Content-Type-Options", "nosniff")
			if err := s.writeCSV(ctx.Context(), ctx.BodyWriter(), workspaceID, f, first); err != nil {
				slog.ErrorContext(ctx.Context(), "the download of an audit log was interrupted", "error", err)
				// Half a file must not look like a whole one: this breaks the connection.
				panic(http.ErrAbortHandler)
			}
		}}, nil
	})
}
