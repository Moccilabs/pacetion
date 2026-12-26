package project

import (
	"context"
	"net/http"
	"strings"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Moccilabs/pacetion/internal/platform/authz"
	"github.com/Moccilabs/pacetion/internal/platform/event"
	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
	"github.com/Moccilabs/pacetion/internal/platform/quota"
	"github.com/Moccilabs/pacetion/internal/project/store"
)

var (
	// It does not say who has it: that may be a project the actor cannot see.
	errIdentifierTaken = httpapi.NewProblem(http.StatusConflict, "identifier_taken",
		"This identifier is or was used by another project of this workspace.")
	errProjectChanged = versionConflict("these settings")

	errEmptyName  = &huma.ErrorDetail{Location: "body.name", Message: "enter a name"}
	errIdentifier = &huma.ErrorDetail{Location: "body.identifier", Message: "use 2 to 6 letters and numbers, starting with a letter"}
	errLead       = &huma.ErrorDetail{Location: "body.lead_id", Message: "choose a member of this workspace who is not a guest"}
)

func invalid(problems ...error) error {
	return huma.Error422UnprocessableEntity("Check the highlighted fields.", problems...)
}

// settings holds the fields of a new project, or the ones that change. The others are nil.
type settings struct {
	Name, Identifier, Description *string
	Visibility                    *Visibility
	Lead                          httpapi.Optional[uuid.UUID]
}

// clean brings the texts into the form in which they are stored, and says what is wrong with them.
func (in *settings) clean() (problems []error) {
	trim := func(field **string) {
		if *field != nil {
			trimmed := strings.TrimSpace(**field)
			*field = &trimmed
		}
	}
	trim(&in.Name)
	trim(&in.Description)
	if in.Name != nil && *in.Name == "" {
		problems = append(problems, errEmptyName)
	}
	if in.Identifier != nil {
		if !identifierPattern.MatchString(*in.Identifier) {
			problems = append(problems, errIdentifier)
		}
		capitals := strings.ToUpper(*in.Identifier)
		in.Identifier = &capitals
	}
	return problems
}

// people returns the new lead, if there is one.
func (in *settings) people() []uuid.UUID {
	if in.Lead.Value == nil {
		return nil
	}
	return []uuid.UUID{*in.Lead.Value}
}

// checkLead returns what is wrong with the new lead, if anything.
func (in *settings) checkLead(c change) error {
	if in.Lead.Value == nil {
		return nil
	}
	lead := authz.Actor{WorkspaceID: c.actor.WorkspaceID, Role: c.roles[*in.Lead.Value]}
	if require(lead, authz.ProjectLead) != nil {
		return errLead
	}
	return nil
}

// defaultStatuses are what every project starts with.
var defaultStatuses = []statusFields{
	{Name: "Backlog", Category: "open", Color: "muted-foreground"},
	{Name: "Not started", Category: "open", Color: "chart-2"},
	{Name: "Working on", Category: "in_progress", Color: "chart-1"},
	{Name: "Completed", Category: "done", Color: "chart-3"},
}

// create makes a project. All fields but the lead have to be set.
func (s *Service) create(ctx context.Context, actor authz.Actor, in settings) (p Project, err error) {
	// Someone without the permission gets that answer, whatever they sent.
	if err := require(actor, authz.ProjectCreate); err != nil {
		return Project{}, err
	}
	if problems := in.clean(); len(problems) > 0 {
		return Project{}, invalid(problems...)
	}
	id, err := uuid.NewV7()
	if err != nil {
		return Project{}, err
	}
	err = s.change(ctx, actor, in.people(), func(c change) error {
		if err := require(c.actor, authz.ProjectCreate); err != nil {
			return err
		}
		if err := in.checkLead(c); err != nil {
			return invalid(err)
		}
		room, err := s.limits.Hold(ctx, c.tx, actor.WorkspaceID, quota.Projects)
		if err != nil {
			return err
		}
		row, err := c.q.CreateProject(ctx, store.CreateProjectParams{
			ID: id, WorkspaceID: actor.WorkspaceID, Name: *in.Name, Identifier: *in.Identifier, Description: *in.Description,
			LeadID: in.Lead.Value, Visibility: string(*in.Visibility),
		})
		if err != nil {
			return err
		}
		if err := room.Check(ctx); err != nil {
			return err
		}
		if err := reserve(ctx, c.q, row); err != nil {
			return err
		}
		for n, status := range defaultStatuses {
			if _, err := addStatus(ctx, c.q, row, status, n+1); err != nil {
				return err
			}
		}
		if *in.Visibility == Private {
			// The one who creates it does not shut themselves out.
			if err := join(ctx, c.q, row, append(in.people(), actor.UserID)...); err != nil {
				return err
			}
		}
		if err := s.publish(ctx, c.tx, c.actor, id, event.ProjectCreated, "project", id, map[string]event.Change{
			"name": {New: row.Name}, "identifier": {New: row.Identifier}, "description": {New: row.Description},
			"lead_id": {New: row.LeadID}, "visibility": {New: row.Visibility},
		}); err != nil {
			return err
		}
		if c.actor, err = withAccess(ctx, c.q, c.actor, false); err != nil {
			return err
		}
		p, err = s.view(ctx, c.tx, c.actor, row)
		return err
	})
	return p, err
}

// reserve makes the current identifier of a project its own for good.
func reserve(ctx context.Context, q *store.Queries, p store.Project) error {
	reserved, err := q.ReserveIdentifier(ctx, store.ReserveIdentifierParams{WorkspaceID: p.WorkspaceID, Identifier: p.Identifier, ProjectID: p.ID})
	if err == nil && reserved == 0 {
		return errIdentifierTaken
	}
	return err
}

// join puts people into a project who may be in it already.
func join(ctx context.Context, q *store.Queries, p store.Project, userIDs ...uuid.UUID) error {
	for _, userID := range userIDs {
		if _, err := addToProject(ctx, q, p, userID); err != nil {
			return err
		}
	}
	return nil
}

// get returns one project.
func (s *Service) get(ctx context.Context, actor authz.Actor, ref string) (p Project, err error) {
	err = s.read(ctx, actor, ref, func(tx pgx.Tx, _ *store.Queries, row store.Project) (err error) {
		p, err = s.view(ctx, tx, actor, row)
		return err
	})
	return p, err
}

// update changes the settings and returns the project. version is the one the actor has seen.
func (s *Service) update(ctx context.Context, actor authz.Actor, ref string, in settings, version int32) (p Project, err error) {
	problems := in.clean()
	err = s.changeProject(ctx, actor, ref, in.people(), false, func(c change, row store.Project) error {
		if err := in.checkLead(c); err != nil {
			problems = append(problems, err)
		}
		if len(problems) > 0 {
			return invalid(problems...)
		}
		if row.Version != version {
			return errProjectChanged
		}
		changed := changes{}
		before := row.LeadID
		set(changed, "name", &row.Name, in.Name)
		set(changed, "identifier", &row.Identifier, in.Identifier)
		set(changed, "description", &row.Description, in.Description)
		set(changed, "visibility", &row.Visibility, (*string)(in.Visibility))
		if in.Lead.Sent && !equal(row.LeadID, in.Lead.Value) {
			changed["lead_id"] = event.Change{Old: row.LeadID, New: in.Lead.Value}
			row.LeadID = in.Lead.Value
		}
		if len(changed) > 0 {
			var err error
			if row, err = c.q.UpdateProject(ctx, store.UpdateProjectParams{
				WorkspaceID: row.WorkspaceID, ID: row.ID, Name: row.Name, Identifier: row.Identifier, Description: row.Description,
				LeadID: row.LeadID, Visibility: row.Visibility,
			}); err != nil {
				return err
			}
			if err := reserve(ctx, c.q, row); err != nil {
				return err
			}
			if Visibility(row.Visibility) == Private {
				// Also the lead until now: one save must not shut them out where two would not.
				for _, lead := range []*uuid.UUID{before, row.LeadID} {
					if lead == nil {
						continue
					}
					if err := join(ctx, c.q, row, *lead); err != nil {
						return err
					}
				}
			}
			if err := s.publish(ctx, c.tx, c.actor, row.ID, event.ProjectUpdated, "project", row.ID, changed); err != nil {
				return err
			}
			if _, ok := changed["visibility"]; ok && Visibility(row.Visibility) == Private {
				if err := s.unassignOutsiders(ctx, c, row); err != nil {
					return err
				}
			}
			// The change may have been about the actor.
			if c.actor, err = withAccess(ctx, c.q, c.actor, false); err != nil {
				return err
			}
		}
		p, err = s.view(ctx, c.tx, c.actor, row)
		return err
	})
	return p, err
}

// unassignOutsiders takes the work items and cycles of a project that became private away from everyone
// who does not see it anymore.
func (s *Service) unassignOutsiders(ctx context.Context, c change, p store.Project) error {
	people, err := s.items.Assignees(ctx, c.tx, p.WorkspaceID, p.ID)
	if err != nil {
		return err
	}
	leads, err := s.cycles.CycleLeads(ctx, c.tx, p.WorkspaceID, p.ID)
	if err != nil {
		return err
	}
	people = append(people, leads...)
	roles, err := s.members.HoldRoles(ctx, c.tx, p.WorkspaceID, people...)
	if err != nil {
		return err
	}
	for _, id := range people {
		if err := s.unassignHidden(ctx, c.tx, c.actor, id, roles[id]); err != nil {
			return err
		}
	}
	return nil
}

func equal[T comparable](a, b *T) bool {
	return a == b || a != nil && b != nil && *a == *b
}

// archive hides the project with everything in it.
func (s *Service) archive(ctx context.Context, actor authz.Actor, ref string) error {
	return s.changeProject(ctx, actor, ref, nil, false, func(c change, row store.Project) error {
		at, err := c.q.ArchiveProject(ctx, store.ArchiveProjectParams{WorkspaceID: row.WorkspaceID, ID: row.ID})
		if err != nil {
			return err
		}
		return s.publish(ctx, c.tx, c.actor, row.ID, event.ProjectArchived, "project", row.ID, map[string]event.Change{"archived_at": {New: at.UTC()}})
	})
}

// restore brings an archived project back as it was. Doing it twice is fine.
func (s *Service) restore(ctx context.Context, actor authz.Actor, ref string) (p Project, err error) {
	err = s.changeProject(ctx, actor, ref, nil, true, func(c change, row store.Project) error {
		if row.ArchivedAt != nil {
			room, err := s.limits.Hold(ctx, c.tx, row.WorkspaceID, quota.Projects)
			if err != nil {
				return err
			}
			restored, err := c.q.RestoreProject(ctx, store.RestoreProjectParams{WorkspaceID: row.WorkspaceID, ID: row.ID, Retention: retention})
			if err != nil {
				return err
			}
			if restored == 0 { // too late
				return httpapi.NotFound()
			}
			if err := room.Check(ctx); err != nil {
				return err
			}
			if err := s.publish(ctx, c.tx, c.actor, row.ID, event.ProjectRestored, "project", row.ID,
				map[string]event.Change{"archived_at": {Old: row.ArchivedAt.UTC()}}); err != nil {
				return err
			}
		}
		p, err = s.view(ctx, c.tx, c.actor, row)
		return err
	})
	return p, err
}
