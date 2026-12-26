// Package authz decides who may do what (AD-9). Modules never write their own
// permission checks: they call Can for one resource and Scope for lists.
package authz

import (
	"slices"

	"github.com/google/uuid"
)

// Permission names one thing a role may do. The names are part of the contract
// with custom roles, so they are never renamed.
type Permission string

const (
	// WorkspaceView allows opening the workspace.
	WorkspaceView Permission = "workspace.view"
	// WorkspaceManage allows changing the settings of the workspace.
	WorkspaceManage Permission = "workspace.manage"
	// WorkspaceDelete allows deleting the workspace.
	WorkspaceDelete Permission = "workspace.delete"
	// WorkspaceExport allows taking a copy of everything in the workspace, also of private projects.
	WorkspaceExport Permission = "workspace.export"
	// AuditLogView allows reading and downloading the audit log, a paid feature.
	AuditLogView Permission = "audit_log.view"
	// ProjectView allows seeing a project and what is in it.
	ProjectView Permission = "project.view"
	// ProjectViewOpen allows seeing every project that is not private.
	ProjectViewOpen Permission = "project.view_open"
	// ProjectCreate allows creating projects.
	ProjectCreate Permission = "project.create"
	// ProjectLead allows being the lead of a project.
	ProjectLead Permission = "project.lead"
	// ProjectManage allows changing the settings, statuses and people of a project, and archiving it.
	ProjectManage Permission = "project.manage"
	// WorkItemCreate allows adding work items to a project.
	WorkItemCreate Permission = "work_item.create"
	// WorkItemEdit allows changing the fields of work items.
	WorkItemEdit Permission = "work_item.edit"
	// WorkItemArchive allows archiving work items and bringing them back.
	WorkItemArchive Permission = "work_item.archive"
	// CycleManage allows planning the cycles of a project. Putting work items into them only needs WorkItemEdit.
	CycleManage Permission = "cycle.manage"
	// PageCreate allows adding pages to a project.
	PageCreate Permission = "page.create"
	// PageEdit allows changing the titles and the texts of pages, and moving, archiving and restoring them.
	PageEdit Permission = "page.edit"
	// ViewShare allows sharing a saved view with everyone who sees the project. A personal view needs only ProjectView.
	ViewShare Permission = "view.share"
	// ViewManage allows changing and deleting saved views that are shared.
	ViewManage Permission = "view.manage"
	// CommentCreate allows adding comments to work items.
	CommentCreate Permission = "comment.create"
	// CommentEdit allows changing and deleting comments. No role has it: it is for whoever wrote them.
	CommentEdit Permission = "comment.edit"
	// AttachmentCreate allows adding files to work items and to new comments.
	AttachmentCreate Permission = "attachment.create"
	// AttachmentDelete allows deleting files from work items and comments.
	AttachmentDelete Permission = "attachment.delete"
	// LabelManage allows changing the labels that all projects share.
	LabelManage Permission = "label.manage"
	// MemberView allows seeing who belongs to the workspace.
	MemberView Permission = "member.view"
	// MemberManage allows inviting and removing people and changing their roles.
	MemberManage Permission = "member.manage"
	// OwnerManage allows the same for owners, and making someone an owner.
	OwnerManage Permission = "owner.manage"
	// BillingManage allows seeing and changing what the workspace pays for, in the cloud.
	BillingManage Permission = "billing.manage"
)

// Role is a named set of permissions.
type Role string

const (
	Owner  Role = "owner"
	Admin  Role = "admin"
	Member Role = "member"
	Guest  Role = "guest"
)

// Roles lists every role, the most powerful first.
func Roles() []Role { return []Role{Owner, Admin, Member, Guest} }

// Permissions that hold in the whole workspace. A role or permission that is not
// listed here is denied.
var workspaceGrants = map[Role][]Permission{
	Owner: {WorkspaceView, WorkspaceManage, WorkspaceDelete, WorkspaceExport, AuditLogView, ProjectView, ProjectViewOpen, ProjectCreate, ProjectLead, ProjectManage,
		WorkItemCreate, WorkItemEdit, WorkItemArchive, CycleManage, PageCreate, PageEdit, ViewShare, ViewManage, CommentCreate, AttachmentCreate, AttachmentDelete, LabelManage, MemberView, MemberManage, OwnerManage, BillingManage},
	Admin: {WorkspaceView, WorkspaceManage, AuditLogView, ProjectView, ProjectViewOpen, ProjectCreate, ProjectLead, ProjectManage,
		WorkItemCreate, WorkItemEdit, WorkItemArchive, CycleManage, PageCreate, PageEdit, ViewShare, ViewManage, CommentCreate, AttachmentCreate, AttachmentDelete, LabelManage, MemberView, MemberManage},
	Member: {WorkspaceView, ProjectViewOpen, ProjectCreate, ProjectLead, MemberView},
	Guest:  {WorkspaceView},
}

var (
	// projectGrants hold for everyone in the projects that they may see.
	projectGrants = []Permission{ProjectView, WorkItemCreate, WorkItemEdit, PageCreate, PageEdit, CommentCreate, AttachmentCreate}
	// memberGrants also hold for everyone but guests there.
	memberGrants = []Permission{CycleManage, ViewShare}
	// leadGrants also hold for the lead of a project.
	leadGrants = []Permission{ProjectManage, WorkItemArchive, AttachmentDelete, ViewManage}
	// creatorGrants also hold for whoever created something, as long as they see its project.
	creatorGrants = []Permission{WorkItemArchive, CommentEdit, AttachmentDelete, ViewManage}
)

// Grants returns the permissions that a role has in the whole workspace. Clients use
// them to decide what to show; the server decides with Can.
func Grants(role Role) []Permission { return slices.Clone(workspaceGrants[role]) }

// RolesWith returns the roles that have a permission in the whole workspace, for lists of people.
func RolesWith(permission Permission) (roles []string) {
	for _, role := range Roles() {
		if slices.Contains(workspaceGrants[role], permission) {
			roles = append(roles, string(role))
		}
	}
	return roles
}

// GrantsIn returns the permissions that the actor has in one project, wherever they come from.
func GrantsIn(actor Actor, resource Resource) []Permission {
	granted := []Permission{}
	for _, permission := range slices.Concat(projectGrants, memberGrants, leadGrants) {
		if Can(actor, permission, resource) {
			granted = append(granted, permission)
		}
	}
	return granted
}

// ToManage returns the permission that is needed to give someone a role, or to change
// or remove someone who has it.
func ToManage(role Role) Permission {
	if role == Owner {
		return OwnerManage
	}
	return MemberManage
}

// Actor is a user acting inside one workspace.
type Actor struct {
	UserID      uuid.UUID
	WorkspaceID uuid.UUID
	Role        Role
	// The projects that the actor may see, and those among them that they lead. Both stay
	// empty for a role that has every permission in all projects anyway.
	Projects, Leads []uuid.UUID
}

// Resource is what the actor wants to touch. ProjectID is empty for resources
// that belong to the workspace itself. CreatorID is only set for things whose creator may
// do more with them than others. OwnerID is only set for what is personal: whatever their role,
// nobody else may do anything with it, or learn that it exists.
type Resource struct {
	WorkspaceID uuid.UUID
	ProjectID   uuid.UUID
	CreatorID   uuid.UUID
	OwnerID     uuid.UUID
}

// Can reports whether the actor may use the permission on one resource.
func Can(actor Actor, permission Permission, resource Resource) bool {
	if resource.WorkspaceID == uuid.Nil || resource.WorkspaceID != actor.WorkspaceID {
		return false
	}
	if resource.OwnerID != uuid.Nil && resource.OwnerID != actor.UserID {
		return false
	}
	if slices.Contains(workspaceGrants[actor.Role], permission) {
		return true
	}
	if resource.ProjectID == uuid.Nil {
		return false
	}
	if resource.CreatorID != uuid.Nil && resource.CreatorID == actor.UserID && slices.Contains(creatorGrants, permission) &&
		Scope(actor, ProjectView).Includes(resource.ProjectID) {
		return true
	}
	return Scope(actor, permission).Includes(resource.ProjectID)
}

// ProjectScope is the set of projects a list, search, count or signal may cover.
// The zero value covers nothing.
type ProjectScope struct {
	All      bool
	Projects []uuid.UUID
}

// Includes reports whether the scope covers the project.
func (s ProjectScope) Includes(projectID uuid.UUID) bool {
	return s.All || slices.Contains(s.Projects, projectID)
}

// Scope returns the projects of the actor's workspace where the permission holds.
// Queries filter with it in SQL.
func Scope(actor Actor, permission Permission) ProjectScope {
	if actor.WorkspaceID == uuid.Nil {
		return ProjectScope{}
	}
	if slices.Contains(workspaceGrants[actor.Role], permission) {
		return ProjectScope{All: true}
	}
	if _, known := workspaceGrants[actor.Role]; !known {
		return ProjectScope{}
	}
	switch {
	case slices.Contains(projectGrants, permission), slices.Contains(memberGrants, permission) && actor.Role != Guest:
		return ProjectScope{Projects: slices.Clone(actor.Projects)}
	case slices.Contains(leadGrants, permission):
		return ProjectScope{Projects: slices.Clone(actor.Leads)}
	}
	return ProjectScope{}
}
