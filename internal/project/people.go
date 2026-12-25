package project

import (
	"context"
	"net/http"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Moccilabs/pacetion/internal/platform/authz"
	"github.com/Moccilabs/pacetion/internal/platform/event"
	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
	"github.com/Moccilabs/pacetion/internal/project/store"
)

var (
	errLeadStays = httpapi.NewProblem(http.StatusConflict, "project_lead",
		"This person leads the project. Choose another lead first.")
	errNotAGuest  = &huma.ErrorDetail{Location: "path.user_id", Message: "choose a guest of this workspace; everyone else sees this project already"}
	errNotAMember = &huma.ErrorDetail{Location: "path.user_id", Message: "choose a member or guest of this workspace; owners and admins see this project already"}
)

func addToProject(ctx context.Context, q *store.Queries, p store.Project, userID uuid.UUID) (added bool, err error) {
	id, err := uuid.NewV7()
	if err != nil {
		return false, err
	}
	n, err := q.AddProjectMember(ctx, store.AddProjectMemberParams{ID: id, WorkspaceID: p.WorkspaceID, ProjectID: p.ID, UserID: userID})
	return n > 0, err
}

// addPerson lets someone see the project who does not see it because of their role: a guest,
// or a member if the project is private. Doing it twice is fine.
func (s *Service) addPerson(ctx context.Context, actor authz.Actor, ref string, userID uuid.UUID) error {
	return s.changeProject(ctx, actor, ref, []uuid.UUID{userID}, false, func(c change, p store.Project) error {
		role, found := c.roles[userID]
		target := authz.Actor{UserID: userID, WorkspaceID: p.WorkspaceID, Role: role}
		open := Visibility(p.Visibility) == Open
		if open && (!found || require(target, authz.ProjectViewOpen) == nil) {
			return invalid(errNotAGuest)
		}
		if !found || authz.Can(target, authz.ProjectView, resource(p)) {
			return invalid(errNotAMember)
		}
		added, err := addToProject(ctx, c.q, p, userID)
		if err != nil || !added {
			return err
		}
		return s.publishPerson(ctx, c.tx, c.actor, event.ProjectMemberAdded, p.ID, userID)
	})
}

// removePerson ends what addPerson did. Work items that the person can no longer see are
// nobody's afterwards.
func (s *Service) removePerson(ctx context.Context, actor authz.Actor, ref string, userID uuid.UUID) error {
	return s.changeProject(ctx, actor, ref, []uuid.UUID{userID}, false, func(c change, p store.Project) error {
		if p.LeadID != nil && *p.LeadID == userID {
			return errLeadStays
		}
		removed, err := c.q.RemoveProjectMember(ctx, store.RemoveProjectMemberParams{WorkspaceID: p.WorkspaceID, ProjectID: p.ID, UserID: userID})
		if err != nil {
			return err
		}
		if removed == 0 {
			return httpapi.NotFound()
		}
		if err := s.publishPerson(ctx, c.tx, c.actor, event.ProjectMemberRemoved, p.ID, userID); err != nil {
			return err
		}
		return s.unassignHidden(ctx, c.tx, c.actor, userID, c.roles[userID])
	})
}

func (s *Service) publishPerson(ctx context.Context, tx pgx.Tx, actor authz.Actor, t event.Type, projectID, userID uuid.UUID) error {
	return s.publish(ctx, tx, actor, projectID, t, "project_member", userID, nil)
}

// unassignHidden takes the work items and cycles away from someone that they can no longer see.
func (s *Service) unassignHidden(ctx context.Context, tx pgx.Tx, actor authz.Actor, userID uuid.UUID, role authz.Role) error {
	person, err := withAccess(ctx, store.New(tx), authz.Actor{UserID: userID, WorkspaceID: actor.WorkspaceID, Role: role}, true)
	if err != nil {
		return err
	}
	return s.takeAway(ctx, tx, actor, userID, authz.Scope(person, authz.ProjectView))
}

// takeAway leaves the work items and cycles that someone has to nobody, except in some projects.
func (s *Service) takeAway(ctx context.Context, tx pgx.Tx, actor authz.Actor, userID uuid.UUID, except authz.ProjectScope) error {
	if err := s.items.Unassign(ctx, tx, actor, userID, except); err != nil {
		return err
	}
	return s.cycles.ClearCycleLead(ctx, tx, actor, userID, except)
}

// RoleChanged takes the projects away from a lead whose new role cannot lead any, and the
// work items and cycles that someone with the new role does not see. They stay in the projects that they
// were added to. tx is the one that changes the role.
func (s *Service) RoleChanged(ctx context.Context, tx pgx.Tx, actor authz.Actor, userID uuid.UUID, role authz.Role) error {
	if require(authz.Actor{WorkspaceID: actor.WorkspaceID, Role: role}, authz.ProjectLead) != nil {
		if err := s.clearLead(ctx, tx, actor, userID); err != nil {
			return err
		}
	}
	return s.unassignHidden(ctx, tx, actor, userID, role)
}

// MemberLeaves takes someone out of all projects, also archived ones, and their work items and
// cycles away from them. tx is the one that ends the membership, and calls this first.
func (s *Service) MemberLeaves(ctx context.Context, tx pgx.Tx, actor authz.Actor, userID uuid.UUID) error {
	if err := s.clearLead(ctx, tx, actor, userID); err != nil {
		return err
	}
	if err := s.takeAway(ctx, tx, actor, userID, authz.ProjectScope{}); err != nil {
		return err
	}
	projects, err := store.New(tx).RemoveFromAllProjects(ctx, store.RemoveFromAllProjectsParams{WorkspaceID: actor.WorkspaceID, UserID: userID})
	if err != nil {
		return err
	}
	for _, id := range projects {
		if err := s.publishPerson(ctx, tx, actor, event.ProjectMemberRemoved, id, userID); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) clearLead(ctx context.Context, tx pgx.Tx, actor authz.Actor, userID uuid.UUID) error {
	projects, err := store.New(tx).ClearLead(ctx, store.ClearLeadParams{WorkspaceID: actor.WorkspaceID, UserID: userID})
	if err != nil {
		return err
	}
	for _, id := range projects {
		if err := s.publish(ctx, tx, actor, id, event.ProjectUpdated, "project", id, map[string]event.Change{"lead_id": {Old: userID}}); err != nil {
			return err
		}
	}
	return nil
}
