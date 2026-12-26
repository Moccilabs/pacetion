package audit

import (
	"reflect"
	"strconv"
	"strings"
	"time"
)

// labels has the name of each field as people see it in the settings.
var labels = map[string]string{
	"name": "Name", "slug": "Workspace URL", "description": "Description", "timezone": "Timezone", "week_start": "Week starts on", "logo_id": "Logo",
	"identifier": "Identifier", "lead_id": "Lead", "visibility": "Visibility", "role": "Role", "expires_at": "Valid until",
	"key": "License key", "valid_until": "Valid until", "features": "Features",
	"metadata": "Metadata", "metadata_url": "Metadata URL", "id_attribute": "ID attribute", "session_hours": "Session length",
	"enabled": "Continue with SSO", "required": "Require SSO", "password": "Password", "email": "Email",
	"provider": "Service", "account": "Account", "app_id": "App ID", "private_key": "Private key", "webhook_secret": "Webhook secret", "bot_token": "Bot token", "repository": "Repository", "project_id": "Project",
	"plan": "Plan", "status": "Payment", "opened_status_id": "Pull request opened", "merged_status_id": "Merged into the main branch", "closed_status_id": "Closed without merging",
}

// words has the values that are names for programs, by field.
var words = map[string]map[string]string{
	"role":       {"owner": "Owner", "admin": "Admin", "member": "Member", "guest": "Guest"},
	"visibility": {"workspace": "Workspace", "private": "Private"},
	"week_start": {"monday": "Monday", "sunday": "Sunday", "saturday": "Saturday"},
	"features":   {"saml": "SAML", "audit_log": "Audit log"},
	"method":     {"password": "With a password", "saml": "With SSO", "clerk": "With Clerk", "reset_link": "With a reset link"},
	"reason": {
		"wrong_password": "Wrong password", "sso_required": "SSO is required", "other_identity": "Another SSO identity is connected",
		"signed_out": "Signed out", "revoked": "Signed out from another session", "new_password": "Password changed",
		"account_closed": "The account was closed", "deleted": "The account was deleted", "banned": "The account was banned",
	},
	"status": {
		"free": "Not needed", "trialing": "Trial", "active": "Active", "cancelled": "Cancelled", "past_due": "Failed", "ended": "Ended",
	},
	"failure": {"disk_full": "The server has no space left", "internal": "Something went wrong"},
}

const (
	// maxValue is how many characters of a value a sentence shows. The entry has all of them.
	maxValue = 80
	nothing  = "none"
)

// text returns one value as people read it.
func text(field string, value any) string {
	switch v := value.(type) {
	case nil:
		return nothing
	case bool:
		if v {
			return "On"
		}
		return "Off"
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	case []any:
		parts := make([]string, len(v))
		for n, part := range v {
			parts[n] = text(field, part)
		}
		if len(parts) == 0 {
			return nothing
		}
		return strings.Join(parts, ", ")
	case string:
		if word, known := words[field][v]; known {
			return word
		}
		if field == "expires_at" || field == "valid_until" {
			if len(v) >= len(time.DateOnly) {
				if day, err := time.Parse(time.DateOnly, v[:len(time.DateOnly)]); err == nil {
					return day.Format("2 Jan 2006")
				}
			}
		}
		return short(v)
	}
	return nothing
}

// short puts a value on one line and cuts it off.
func short(value string) string {
	value = strings.Join(strings.Fields(value), " ")
	if value == "" {
		return nothing
	}
	if characters := []rune(value); len(characters) > maxValue {
		return string(characters[:maxValue]) + "…"
	}
	return value
}

// describe says how one field changed, such as "Session length: 12 → 8 hours".
func describe(c auditChange) string {
	label, known := labels[c.Field]
	if !known {
		label = c.Field
	}
	if c.Secret || c.Field == "logo_id" {
		return label + " changed"
	}
	before, after := c.Old, c.New
	if c.OldName != "" {
		before = c.OldName
	}
	if c.NewName != "" {
		after = c.NewName
	}
	unit := ""
	if c.Field == "session_hours" {
		unit = " hours"
		if after == 1.0 {
			unit = " hour"
		}
	}
	if isEmpty(before) {
		return label + ": " + text(c.Field, after) + unit
	}
	return label + ": " + text(c.Field, before) + " → " + text(c.Field, after) + unit
}

func isEmpty(value any) bool {
	if list, ok := value.([]any); ok {
		return len(list) == 0
	}
	return value == nil || value == ""
}

// changesOnly lists what changed. A field that was set again to what it was is no change.
func changesOnly(e auditEntry) string {
	var parts []string
	for _, c := range e.Changes {
		if !c.Secret && reflect.DeepEqual(c.Old, c.New) {
			continue
		}
		parts = append(parts, describe(c))
	}
	return strings.Join(parts, "; ")
}

func always(sentence string) func(auditEntry) string {
	return func(auditEntry) string { return sentence }
}

func nameOfSubject(e auditEntry) string { return short(e.Subject.Name) }

func emailOfSubject(e auditEntry) string {
	if e.Subject.Email != "" {
		return e.Subject.Email
	}
	return nameOfSubject(e)
}

func changesOfSubject(e auditEntry) string { return nameOfSubject(e) + " · " + changesOnly(e) }

func (e auditEntry) change(field string) auditChange {
	for _, c := range e.Changes {
		if c.Field == field {
			return c
		}
	}
	return auditChange{}
}

// withAccount names the account at the other service, such as an organization.
func withAccount(e auditEntry) string {
	c := e.change("account")
	account := c.New
	if account == nil {
		account = c.Old
	}
	if account == nil {
		return nameOfSubject(e)
	}
	return nameOfSubject(e) + " · " + text("account", account)
}

// changedIntegration names what the change is about: a repository, or a project.
func changedIntegration(e auditEntry) string {
	parts := []string{nameOfSubject(e)}
	if repository := e.change("repository").New; repository != nil {
		parts = append(parts, text("repository", repository))
	} else if e.Project != nil {
		parts = append(parts, short(e.Project.Name))
	}
	return strings.Join(append(parts, changesOnly(e)), " · ")
}

// withRole is about the role that somebody got or would have got.
func withRole(e auditEntry) string {
	c := e.change("role")
	role := c.New
	if role == nil {
		role = c.Old
	}
	if role == nil {
		return nameOfSubject(e)
	}
	return nameOfSubject(e) + " as " + text("role", role)
}

func changedRole(e auditEntry) string {
	c := e.change("role")
	return nameOfSubject(e) + ": " + text("role", c.Old) + " → " + text("role", c.New)
}

func newProject(e auditEntry) string {
	if e.change("visibility").New == "private" {
		return nameOfSubject(e) + " (private)"
	}
	return nameOfSubject(e)
}

func inProject(word string) func(auditEntry) string {
	return func(e auditEntry) string {
		project := nothing
		if e.Project != nil {
			project = short(e.Project.Name)
		}
		return project + word + nameOfSubject(e)
	}
}

// reasonAndMethod says why something was refused, or else how it was done.
func reasonAndMethod(e auditEntry) string {
	if count, ok := e.change(fieldCount).New.(float64); ok {
		return counted(count, "more attempt") + " within an hour"
	}
	if reason := e.change("reason").New; reason != nil {
		return text("reason", reason)
	}
	return text("method", e.change("method").New)
}

func endedSessions(e auditEntry) string {
	reason := text("reason", e.change("reason").New)
	if count, ok := e.change(fieldCount).New.(float64); ok && count > 1 {
		return reason + " (" + counted(count, "session") + ")"
	}
	return reason
}

func exported(e auditEntry) string {
	projects, _ := e.change("project_count").New.(float64)
	items, _ := e.change("work_item_count").New.(float64)
	return counted(projects, "project") + ", " + counted(items, "work item")
}

func whyExportFailed(e auditEntry) string { return text("failure", e.change("failure").New) }

// counted returns "1 project" or "3 projects".
func counted(count float64, noun string) string {
	if count != 1 {
		noun += "s"
	}
	return text("", count) + " " + noun
}
