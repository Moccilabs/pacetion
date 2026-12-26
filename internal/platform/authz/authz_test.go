package authz

import (
	"slices"
	"testing"

	"github.com/google/uuid"
)

func TestCan(t *testing.T) {
	home, other := uuid.New(), uuid.New()
	shared, hidden, led := uuid.New(), uuid.New(), uuid.New()
	ben, someone := uuid.New(), uuid.New()
	guest := Actor{UserID: ben, WorkspaceID: home, Role: Guest, Projects: []uuid.UUID{shared}}
	member := Actor{WorkspaceID: home, Role: Member, Projects: []uuid.UUID{shared, led}, Leads: []uuid.UUID{led}}

	for name, tc := range map[string]struct {
		actor      Actor
		permission Permission
		resource   Resource
		want       bool
	}{
		"owner opens workspace":         {Actor{WorkspaceID: home, Role: Owner}, WorkspaceView, Resource{WorkspaceID: home}, true},
		"admin sees any project":        {Actor{WorkspaceID: home, Role: Admin}, ProjectView, Resource{WorkspaceID: home, ProjectID: hidden}, true},
		"member sees open project":      {member, ProjectView, Resource{WorkspaceID: home, ProjectID: shared}, true},
		"member misses private one":     {member, ProjectView, Resource{WorkspaceID: home, ProjectID: hidden}, false},
		"member creates projects":       {member, ProjectCreate, Resource{WorkspaceID: home}, true},
		"guest creates no projects":     {guest, ProjectCreate, Resource{WorkspaceID: home}, false},
		"guest leads no projects":       {guest, ProjectLead, Resource{WorkspaceID: home}, false},
		"admin manages any project":     {Actor{WorkspaceID: home, Role: Admin}, ProjectManage, Resource{WorkspaceID: home, ProjectID: hidden}, true},
		"lead manages own project":      {member, ProjectManage, Resource{WorkspaceID: home, ProjectID: led}, true},
		"lead leaves others alone":      {member, ProjectManage, Resource{WorkspaceID: home, ProjectID: shared}, false},
		"guest manages no project":      {guest, ProjectManage, Resource{WorkspaceID: home, ProjectID: shared}, false},
		"guest creates items":           {guest, WorkItemCreate, Resource{WorkspaceID: home, ProjectID: shared}, true},
		"guest edits shared items":      {guest, WorkItemEdit, Resource{WorkspaceID: home, ProjectID: shared, CreatorID: someone}, true},
		"guest edits no hidden items":   {guest, WorkItemEdit, Resource{WorkspaceID: home, ProjectID: hidden}, false},
		"guest archives no items":       {guest, WorkItemArchive, Resource{WorkspaceID: home, ProjectID: shared, CreatorID: someone}, false},
		"guest archives own items":      {guest, WorkItemArchive, Resource{WorkspaceID: home, ProjectID: shared, CreatorID: ben}, true},
		"not in a project they lost":    {guest, WorkItemArchive, Resource{WorkspaceID: home, ProjectID: hidden, CreatorID: ben}, false},
		"creator gets nothing else":     {guest, ProjectManage, Resource{WorkspaceID: home, ProjectID: shared, CreatorID: ben}, false},
		"member archives no items":      {member, WorkItemArchive, Resource{WorkspaceID: home, ProjectID: shared, CreatorID: someone}, false},
		"lead archives items":           {member, WorkItemArchive, Resource{WorkspaceID: home, ProjectID: led, CreatorID: someone}, true},
		"admin archives items":          {Actor{WorkspaceID: home, Role: Admin}, WorkItemArchive, Resource{WorkspaceID: home, ProjectID: hidden}, true},
		"nobody is the unknown creator": {Actor{WorkspaceID: home, Role: Guest, Projects: []uuid.UUID{shared}}, WorkItemArchive, Resource{WorkspaceID: home, ProjectID: shared}, false},
		"member plans cycles":           {member, CycleManage, Resource{WorkspaceID: home, ProjectID: shared}, true},
		"member plans no hidden cycles": {member, CycleManage, Resource{WorkspaceID: home, ProjectID: hidden}, false},
		"guest plans no cycles":         {guest, CycleManage, Resource{WorkspaceID: home, ProjectID: shared}, false},
		"admin plans any cycles":        {Actor{WorkspaceID: home, Role: Admin}, CycleManage, Resource{WorkspaceID: home, ProjectID: hidden}, true},
		"guest comments":                {guest, CommentCreate, Resource{WorkspaceID: home, ProjectID: shared}, true},
		"guest misses hidden comments":  {guest, CommentCreate, Resource{WorkspaceID: home, ProjectID: hidden}, false},
		"guest edits own comments":      {guest, CommentEdit, Resource{WorkspaceID: home, ProjectID: shared, CreatorID: ben}, true},
		"guest edits no other comments": {guest, CommentEdit, Resource{WorkspaceID: home, ProjectID: shared, CreatorID: someone}, false},
		"owner edits no other comments": {Actor{UserID: ben, WorkspaceID: home, Role: Owner}, CommentEdit, Resource{WorkspaceID: home, ProjectID: shared, CreatorID: someone}, false},
		"owner edits own comments":      {Actor{UserID: ben, WorkspaceID: home, Role: Owner}, CommentEdit, Resource{WorkspaceID: home, ProjectID: shared, CreatorID: ben}, true},
		"guest attaches files":          {guest, AttachmentCreate, Resource{WorkspaceID: home, ProjectID: shared}, true},
		"guest attaches none elsewhere": {guest, AttachmentCreate, Resource{WorkspaceID: home, ProjectID: hidden}, false},
		"guest deletes own files":       {guest, AttachmentDelete, Resource{WorkspaceID: home, ProjectID: shared, CreatorID: ben}, true},
		"guest deletes no other files":  {guest, AttachmentDelete, Resource{WorkspaceID: home, ProjectID: shared, CreatorID: someone}, false},
		"lead deletes files":            {member, AttachmentDelete, Resource{WorkspaceID: home, ProjectID: led, CreatorID: someone}, true},
		"admin deletes files":           {Actor{WorkspaceID: home, Role: Admin}, AttachmentDelete, Resource{WorkspaceID: home, ProjectID: hidden}, true},
		"member shares views":           {member, ViewShare, Resource{WorkspaceID: home, ProjectID: shared}, true},
		"guest shares no views":         {guest, ViewShare, Resource{WorkspaceID: home, ProjectID: shared, CreatorID: ben}, false},
		"lead changes shared views":     {member, ViewManage, Resource{WorkspaceID: home, ProjectID: led, CreatorID: someone}, true},
		"member changes no other views": {member, ViewManage, Resource{WorkspaceID: home, ProjectID: shared, CreatorID: someone}, false},
		"admin changes shared views":    {Actor{WorkspaceID: home, Role: Admin}, ViewManage, Resource{WorkspaceID: home, ProjectID: hidden}, true},
		"guest changes own views":       {guest, ViewManage, Resource{WorkspaceID: home, ProjectID: shared, CreatorID: ben, OwnerID: ben}, true},
		"owner changes no private ones": {Actor{WorkspaceID: home, Role: Owner}, ViewManage, Resource{WorkspaceID: home, ProjectID: shared, CreatorID: ben, OwnerID: ben}, false},
		"owner sees no private ones":    {Actor{UserID: someone, WorkspaceID: home, Role: Owner}, ProjectView, Resource{WorkspaceID: home, ProjectID: shared, OwnerID: ben}, false},
		"admin manages labels":          {Actor{WorkspaceID: home, Role: Admin}, LabelManage, Resource{WorkspaceID: home}, true},
		"lead manages no labels":        {member, LabelManage, Resource{WorkspaceID: home}, false},
		"guest opens workspace":         {guest, WorkspaceView, Resource{WorkspaceID: home}, true},
		"guest sees shared project":     {guest, ProjectView, Resource{WorkspaceID: home, ProjectID: shared}, true},
		"guest misses other project":    {guest, ProjectView, Resource{WorkspaceID: home, ProjectID: hidden}, false},
		"guest misses project list":     {guest, ProjectView, Resource{WorkspaceID: home}, false},
		"admin manages members":         {Actor{WorkspaceID: home, Role: Admin}, ToManage(Admin), Resource{WorkspaceID: home}, true},
		"admin leaves owners alone":     {Actor{WorkspaceID: home, Role: Admin}, ToManage(Owner), Resource{WorkspaceID: home}, false},
		"owner manages owners":          {Actor{WorkspaceID: home, Role: Owner}, ToManage(Owner), Resource{WorkspaceID: home}, true},
		"admin changes settings":        {Actor{WorkspaceID: home, Role: Admin}, WorkspaceManage, Resource{WorkspaceID: home}, true},
		"member changes no settings":    {Actor{WorkspaceID: home, Role: Member}, WorkspaceManage, Resource{WorkspaceID: home}, false},
		"owner deletes the workspace":   {Actor{WorkspaceID: home, Role: Owner}, WorkspaceDelete, Resource{WorkspaceID: home}, true},
		"admin deletes no workspace":    {Actor{WorkspaceID: home, Role: Admin}, WorkspaceDelete, Resource{WorkspaceID: home}, false},
		"member sees members":           {Actor{WorkspaceID: home, Role: Member}, MemberView, Resource{WorkspaceID: home}, true},
		"member manages nobody":         {Actor{WorkspaceID: home, Role: Member}, ToManage(Guest), Resource{WorkspaceID: home}, false},
		"guest misses the member list":  {guest, MemberView, Resource{WorkspaceID: home}, false},
		"owner of another workspace":    {Actor{WorkspaceID: other, Role: Owner}, WorkspaceView, Resource{WorkspaceID: home}, false},
		"unknown role":                  {Actor{WorkspaceID: home, Role: "root"}, WorkspaceView, Resource{WorkspaceID: home}, false},
		"unknown permission":            {Actor{WorkspaceID: home, Role: Owner}, "workspace.explode", Resource{WorkspaceID: home}, false},
		"zero actor and zero resource":  {Actor{Role: Owner}, WorkspaceView, Resource{}, false},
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
	s := Scope(Actor{WorkspaceID: home, Role: Guest, Projects: []uuid.UUID{shared}}, ProjectView)
	if s.All || !s.Includes(shared) || s.Includes(uuid.New()) {
		t.Errorf("guest scope = %+v", s)
	}
	led := uuid.New()
	member := Actor{WorkspaceID: home, Role: Member, Projects: []uuid.UUID{shared, led}, Leads: []uuid.UUID{led}}
	if s := Scope(member, ProjectManage); s.All || !s.Includes(led) || s.Includes(shared) {
		t.Errorf("scope of a lead = %+v", s)
	}
	if got := GrantsIn(member, Resource{WorkspaceID: home, ProjectID: led}); !slices.Equal(got, []Permission{ProjectView, WorkItemCreate, WorkItemEdit, PageCreate, PageEdit, CommentCreate, AttachmentCreate, CycleManage, ViewShare, ProjectManage, WorkItemArchive, AttachmentDelete, ViewManage}) {
		t.Errorf("a lead has %v", got)
	}
	if got := GrantsIn(member, Resource{WorkspaceID: home, ProjectID: shared}); !slices.Equal(got, []Permission{ProjectView, WorkItemCreate, WorkItemEdit, PageCreate, PageEdit, CommentCreate, AttachmentCreate, CycleManage, ViewShare}) {
		t.Errorf("a member has %v", got)
	}
	for _, actor := range []Actor{{}, {Role: Owner}, {WorkspaceID: home, Role: "root", Projects: []uuid.UUID{shared}}} {
		if s := Scope(actor, ProjectView); s.All || len(s.Projects) > 0 {
			t.Errorf("Scope(%+v) = %+v, want nothing", actor, s)
		}
	}
}

func TestRolesWith(t *testing.T) {
	if got := RolesWith(ProjectView); !slices.Equal(got, []string{"owner", "admin"}) {
		t.Errorf("see every project: %v", got)
	}
	if got := RolesWith(ProjectViewOpen); !slices.Equal(got, []string{"owner", "admin", "member"}) {
		t.Errorf("see open projects: %v", got)
	}
}
