package authz

import (
	"testing"

	"github.com/google/uuid"
)

func TestCan(t *testing.T) {
	home, other := uuid.New(), uuid.New()
	shared, hidden := uuid.New(), uuid.New()
	guest := Actor{WorkspaceID: home, Role: Guest, SharedProjects: []uuid.UUID{shared}}

	for name, tc := range map[string]struct {
		actor      Actor
		permission Permission
		resource   Resource
		want       bool
	}{
		"owner opens workspace":        {Actor{WorkspaceID: home, Role: Owner}, WorkspaceView, Resource{WorkspaceID: home}, true},
		"member sees any project":      {Actor{WorkspaceID: home, Role: Member}, ProjectView, Resource{home, hidden}, true},
		"guest opens workspace":        {guest, WorkspaceView, Resource{WorkspaceID: home}, true},
		"guest sees shared project":    {guest, ProjectView, Resource{home, shared}, true},
		"guest misses other project":   {guest, ProjectView, Resource{home, hidden}, false},
		"guest misses project list":    {guest, ProjectView, Resource{WorkspaceID: home}, false},
		"admin manages members":        {Actor{WorkspaceID: home, Role: Admin}, ToManage(Admin), Resource{WorkspaceID: home}, true},
		"admin leaves owners alone":    {Actor{WorkspaceID: home, Role: Admin}, ToManage(Owner), Resource{WorkspaceID: home}, false},
		"owner manages owners":         {Actor{WorkspaceID: home, Role: Owner}, ToManage(Owner), Resource{WorkspaceID: home}, true},
		"admin changes settings":       {Actor{WorkspaceID: home, Role: Admin}, WorkspaceManage, Resource{WorkspaceID: home}, true},
		"member changes no settings":   {Actor{WorkspaceID: home, Role: Member}, WorkspaceManage, Resource{WorkspaceID: home}, false},
		"owner deletes the workspace":  {Actor{WorkspaceID: home, Role: Owner}, WorkspaceDelete, Resource{WorkspaceID: home}, true},
		"admin deletes no workspace":   {Actor{WorkspaceID: home, Role: Admin}, WorkspaceDelete, Resource{WorkspaceID: home}, false},
		"member sees members":          {Actor{WorkspaceID: home, Role: Member}, MemberView, Resource{WorkspaceID: home}, true},
		"member manages nobody":        {Actor{WorkspaceID: home, Role: Member}, ToManage(Guest), Resource{WorkspaceID: home}, false},
		"guest misses the member list": {guest, MemberView, Resource{WorkspaceID: home}, false},
		"owner of another workspace":   {Actor{WorkspaceID: other, Role: Owner}, WorkspaceView, Resource{WorkspaceID: home}, false},
		"unknown role":                 {Actor{WorkspaceID: home, Role: "root"}, WorkspaceView, Resource{WorkspaceID: home}, false},
		"unknown permission":           {Actor{WorkspaceID: home, Role: Owner}, "workspace.explode", Resource{WorkspaceID: home}, false},
		"zero actor and zero resource": {Actor{Role: Owner}, WorkspaceView, Resource{}, false},
	} {
		t.Run(name, func(t *testing.T) {
			if got := Can(tc.actor, tc.permission, tc.resource); got != tc.want {
				t.Errorf("Can() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestScope(t *testing.T) {
	home, shared := uuid.New(), uuid.New()
	if s := Scope(Actor{WorkspaceID: home, Role: Admin}, ProjectView); !s.All {
		t.Error("admin should cover all projects")
	}
	s := Scope(Actor{WorkspaceID: home, Role: Guest, SharedProjects: []uuid.UUID{shared}}, ProjectView)
	if s.All || !s.Includes(shared) || s.Includes(uuid.New()) {
		t.Errorf("guest scope = %+v", s)
	}
	for _, actor := range []Actor{{}, {Role: Owner}, {WorkspaceID: home, Role: "root", SharedProjects: []uuid.UUID{shared}}} {
		if s := Scope(actor, ProjectView); s.All || len(s.Projects) > 0 {
			t.Errorf("Scope(%+v) = %+v, want nothing", actor, s)
		}
	}
}
