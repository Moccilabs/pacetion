// Package audit keeps a log of who changed access, settings and security, in every workspace. The
// core publishes the events and knows nothing of it (AD-7); recorder.go makes entries of them in
// the same transaction. Nobody can change or delete an entry: the database refuses it.
package audit

import (
	"github.com/Moccilabs/pacetion/internal/platform/event"
)

// auditGroup is what people filter by. The names are part of the API, so they never change.
type auditGroup string

const (
	GroupMembers           auditGroup = "members"
	GroupInvites           auditGroup = "invites"
	GroupProjectAccess     auditGroup = "project_access"
	GroupSecurity          auditGroup = "security"
	GroupWorkspaceSettings auditGroup = "workspace_settings"
	GroupIntegrations      auditGroup = "integrations"
	GroupSAML              auditGroup = "saml"
	GroupLicense           auditGroup = "license"
	GroupExports           auditGroup = "exports"
	GroupArchive           auditGroup = "archive"
)

// kind is what the log says about one type of event.
type kind struct {
	group auditGroup
	title string
	// details makes a sentence of an entry. web/src/ee/audit-log-text.ts has the same ones, and
	// testdata/sentences.json keeps the two alike.
	details func(e auditEntry) string
}

// kinds has every type that is audited: a test compares it with event.Kinds.
var kinds = map[string]kind{
	string(event.MemberJoined):      {GroupMembers, "Member joined", withRole},
	string(event.MemberRoleChanged): {GroupMembers, "Role changed", changedRole},
	string(event.MemberRemoved):     {GroupMembers, "Member removed", emailOfSubject},

	string(event.InviteCreated):   {GroupInvites, "Member invited", withRole},
	string(event.InviteRevoked):   {GroupInvites, "Invite revoked", withRole},
	string(event.InviteExpired):   {GroupInvites, "Invite ended early", nameOfSubject},
	string(event.JoinLinkCreated): {GroupInvites, "Join link created", changesOnly},
	string(event.JoinLinkRevoked): {GroupInvites, "Join link revoked", always("The link no longer works")},

	string(event.ProjectCreated):       {GroupProjectAccess, "Project created", newProject},
	string(event.ProjectUpdated):       {GroupProjectAccess, "Project settings changed", changesOfSubject},
	string(event.ProjectMemberAdded):   {GroupProjectAccess, "Project shared", inProject(" with ")},
	string(event.ProjectMemberRemoved): {GroupProjectAccess, "Project access removed", inProject(" without ")},

	string(event.SignedIn):          {GroupSecurity, "Signed in", reasonAndMethod},
	string(event.SignInFailed):      {GroupSecurity, "Sign-in failed", reasonAndMethod},
	string(event.PasswordChanged):   {GroupSecurity, "Password changed", reasonAndMethod},
	string(event.PasswordRefused):   {GroupSecurity, "Password change failed", reasonAndMethod},
	string(event.SessionsEnded):     {GroupSecurity, "Session ended", endedSessions},
	string(event.IdentityConnected): {GroupSecurity, "SSO connected", always("Can sign in with SSO from now on")},
	string(event.AccountClosed):     {GroupSecurity, "Account closed", reasonAndMethod},
	string(event.AccountReopened):   {GroupSecurity, "Account reopened", always("Can sign in again")},
	string(event.EmailChanged):      {GroupSecurity, "Email changed", changesOnly},

	string(event.WorkspaceCreated): {GroupWorkspaceSettings, "Workspace created", nameOfSubject},
	string(event.WorkspaceUpdated): {GroupWorkspaceSettings, "Workspace settings changed", changesOnly},
	string(event.BillingChanged):   {GroupWorkspaceSettings, "Plan changed", changesOnly},

	string(event.IntegrationConnected):    {GroupIntegrations, "Integration connected", withAccount},
	string(event.IntegrationUpdated):      {GroupIntegrations, "Integration settings changed", changedIntegration},
	string(event.IntegrationDisconnected): {GroupIntegrations, "Integration disconnected", withAccount},

	string(event.SAMLSettingsChanged): {GroupSAML, "SAML settings changed", changesOnly},

	string(event.LicenseInstalled): {GroupLicense, "License installed", changesOnly},

	string(event.ExportStarted):   {GroupExports, "Export started", always("The whole workspace")},
	string(event.ExportCompleted): {GroupExports, "Export completed", exported},
	string(event.ExportFailed):    {GroupExports, "Export failed", whyExportFailed},

	string(event.ProjectArchived):   {GroupArchive, "Project archived", nameOfSubject},
	string(event.ProjectRestored):   {GroupArchive, "Project restored", nameOfSubject},
	string(event.ProjectDeleted):    {GroupArchive, "Project deleted", nameOfSubject},
	string(event.WorkspaceArchived): {GroupArchive, "Workspace deleted", nameOfSubject},
	string(event.WorkspaceRestored): {GroupArchive, "Workspace restored", nameOfSubject},
}

// eventsOf returns the types of events in several groups.
func eventsOf(groups []auditGroup) []string {
	events := []string{}
	for name, kind := range kinds {
		for _, group := range groups {
			if kind.group == group {
				events = append(events, name)
			}
		}
	}
	return events
}

// titleOf returns what people call an event. One that only another version knows keeps its name.
func titleOf(event string) string {
	if kind, known := kinds[event]; known {
		return kind.title
	}
	return event
}

func detailsOf(e auditEntry) string {
	if kind, known := kinds[e.Event]; known {
		return kind.details(e)
	}
	return changesOnly(e)
}
