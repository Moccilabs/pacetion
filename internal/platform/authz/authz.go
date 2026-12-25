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
	// ProjectView allows seeing a project and what is in it.
	ProjectView Permission = "project.view"
	// MemberView allows seeing who belongs to the workspace.
	MemberView Permission = "member.view"
	// MemberManage allows inviting and removing people and changing their roles.
	MemberManage Permission = "member.manage"
	// OwnerManage allows the same for owners, and making someone an owner.
	OwnerManage Permission = "owner.manage"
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
	Owner:  {WorkspaceView, WorkspaceManage, WorkspaceDelete, ProjectView, MemberView, MemberManage, OwnerManage},
	Admin:  {WorkspaceView, WorkspaceManage, ProjectView, MemberView, MemberManage},
	Member: {WorkspaceView, ProjectView, MemberView},
	Guest:  {WorkspaceView},
}

// Permissions a guest has inside the projects shared with them.
var sharedProjectGrants = []Permission{ProjectView}

// Grants returns the permissions that a role has in the whole workspace. Clients use
// them to decide what to show; the server decides with Can.
func Grants(role Role) []Permission { return slices.Clone(workspaceGrants[role]) }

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
	UserID         uuid.UUID
	WorkspaceID    uuid.UUID
	Role           Role
	SharedProjects []uuid.UUID // only used for guests
}

// Resource is what the actor wants to touch. ProjectID is empty for resources
// that belong to the workspace itself.
type Resource struct {
	WorkspaceID uuid.UUID
	ProjectID   uuid.UUID
}

// Can reports whether the actor may use the permission on one resource.
func Can(actor Actor, permission Permission, resource Resource) bool {
	if resource.WorkspaceID == uuid.Nil || resource.WorkspaceID != actor.WorkspaceID {
		return false
	}
	if slices.Contains(workspaceGrants[actor.Role], permission) {
		return true
	}
	return resource.ProjectID != uuid.Nil && Scope(actor, permission).Includes(resource.ProjectID)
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
	if actor.Role == Guest && slices.Contains(sharedProjectGrants, permission) {
		return ProjectScope{Projects: slices.Clone(actor.SharedProjects)}
	}
	return ProjectScope{}
}
