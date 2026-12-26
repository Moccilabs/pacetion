package demo

import (
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
)

// Operations is the one place that says what works in demo mode: true for every operation of the API
// that a visitor may use, as far as their role allows it, and false for what the mode turns off. What
// is missing here is refused, and a test fails until somebody decides.
//
// Refuse what sends an email, stores a file, reaches other servers, takes a copy of the workspace,
// lets somebody else in, needs an account that lasts, or creates another workspace. Everything else
// is what the demo is for.
var Operations = map[string]bool{
	"get-instance": true,
	"open-demo":    true,
	"get-demo":     true,

	// Accounts last as long as the demo. Nobody signs in to one, or takes it with them.
	"setup":              false,
	"register":           false,
	"login":              false,
	"logout":             true,
	"forgot-password":    false,
	"check-reset-link":   false,
	"reset-password":     false,
	"get-me":             true,
	"update-me":          true,
	"change-password":    false,
	"set-my-picture":     false,
	"remove-my-picture":  true,
	"list-sessions":      true,
	"end-session":        true,
	"end-other-sessions": true,

	// A visitor has one workspace, and no way out of it or into another one.
	"list-workspaces":       true,
	"create-workspace":      false,
	"check-workspace-slug":  false,
	"get-workspace":         true,
	"update-workspace":      true,
	"archive-workspace":     false,
	"transfer-workspace":    false,
	"get-workspace-logo":    true,
	"set-workspace-logo":    false,
	"remove-workspace-logo": true,
	"list-members":          true,
	"list-roles":            true,
	"change-member-role":    true,
	"remove-member":         false,
	"list-pictures":         true,
	"get-picture":           true,
	"stream-events":         true,

	"list-invites":     false,
	"create-invites":   false,
	"renew-invite":     false,
	"revoke-invite":    false,
	"look-up-invite":   false,
	"accept-invite":    false,
	"ensure-join-link": false,
	"reset-join-link":  false,

	"list-exports":    false,
	"create-export":   false,
	"download-export": false,
	"export-project":  true, // a list of work items as CSV

	"list-imports":           false,
	"create-import":          false,
	"get-import":             false,
	"set-import-mapping":     false,
	"preview-import":         false,
	"list-import-problems":   false,
	"start-import":           false,
	"download-left-out-rows": false,

	// GitHub sends nothing to a demo either: nobody can connect it.
	"list-integrations":             false,
	"prepare-github":                false,
	"get-github":                    false,
	"save-github-app":               false,
	"finish-github-installation":    false,
	"disconnect-github":             false,
	"list-github-repositories":      false,
	"set-github-repository-project": false,
	"list-github-status-changes":    false,
	"set-github-status-changes":     false,
	"list-github-deliveries":        false,
	"process-github-delivery":       false,
	"receive-github-webhook":        false,
	// Slack is another server, too.
	"get-slack":          false,
	"save-slack-token":   false,
	"disconnect-slack":   false,
	"list-slack-people":  false,
	"match-slack-people": false,
	"send-slack-test":    false,

	"create-attachment":   false,
	"list-attachments":    true,
	"download-attachment": true,
	"delete-attachment":   true,

	"list-projects":         true,
	"create-project":        true,
	"get-project":           true,
	"update-project":        true,
	"archive-project":       true,
	"restore-project":       true,
	"get-project-overview":  true,
	"list-project-members":  true,
	"add-project-member":    true,
	"remove-project-member": true,
	"list-project-people":   true,
	"list-statuses":         true,
	"create-status":         true,
	"update-status":         true,
	"delete-status":         true,
	"reorder-statuses":      true,
	"list-labels":           true,
	"create-label":          true,
	"update-label":          true,
	"delete-label":          true,
	"list-archive":          true,

	"list-cycles":        true,
	"create-cycle":       true,
	"get-cycle":          true,
	"update-cycle":       true,
	"delete-cycle":       true,
	"get-cycle-progress": true,
	"complete-cycle":     true,

	"list-views":  true,
	"create-view": true,
	"get-view":    true,
	"update-view": true,
	"delete-view": true,

	"list-pages":           true,
	"create-page":          true,
	"get-page":             true,
	"update-page":          true,
	"move-page":            true,
	"archive-page":         true,
	"restore-page":         true,
	"add-page-favorite":    true,
	"remove-page-favorite": true,
	"visit-page":           true,
	"create-page-file":     false,
	"download-page-file":   true,
	"list-docs":            true,
	"list-references":      true,
	"open-document":        true,

	"list-work-items":              true,
	"list-work-item-groups":        true,
	"search-work-items":            true,
	"list-work-item-refs":          true,
	"create-work-item":             true,
	"get-work-item":                true,
	"get-work-item-details":        true,
	"get-work-item-neighbors":      true,
	"list-work-item-activity":      true,
	"update-work-item":             true,
	"update-work-items":            true,
	"move-work-item":               true,
	"archive-work-items":           true,
	"restore-work-items":           true,
	"list-work-item-links":         true,
	"list-work-item-pull-requests": true, // always none
	"link-work-item":               true,
	"unlink-work-item":             true,
	"create-comment":               true,
	"update-comment":               true,
	"delete-comment":               true,
	"get-document":                 true,
	"save-document":                true,

	"get-home":              true,
	"get-team-performance":  true,
	"list-latest-activity":  true,
	"list-your-work":        true,
	"list-your-work-groups": true,

	"list-inbox":          true,
	"count-inbox":         true,
	"read-inbox":          true,
	"get-notification":    true,
	"update-notification": true,
	"get-subscription":    true,
	"set-subscription":    true,

	// What somebody wants to hear about is theirs to try. The demo sends no email to stop.
	"get-notification-settings":    true,
	"update-notification-settings": true,
	"unsubscribe":                  false,
	"look-up-unsubscribe-link":     false,

	// Paid features need a license or an admin, and a demo has neither.
	"get-license":            false,
	"save-license":           false,
	"get-saml":               false,
	"save-saml":              false,
	"switch-saml":            false,
	"test-saml":              false,
	"start-saml":             false,
	"receive-saml":           false,
	"connect-saml":           false,
	"list-audit-log":         false,
	"list-audit-log-people":  false,
	"export-audit-log":       false,
	"receive-payment-report": false,
	"sign-in-with-clerk":     false, // only in the cloud
	"receive-clerk-report":   false,
	"get-billing":            false,
	"open-checkout":          false,
	"cancel-checkout":        false,
	"open-payment-page":      false,
	"list-invoices":          false,
	"download-invoice":       false,
	"download-invoices":      false,
	"receive-billing-report": false,
	"probe-paid-feature":     false, // only in builds for tests
	"probe-paid-settings":    false,
}

var errDisabled = httpapi.NewProblem(http.StatusForbidden, "demo_disabled",
	"This is turned off in the demo. Install Pacetion on your own server to use it.")

// Restrict returns a group that refuses everything which Operations turns off, before anything else
// looks at the request.
func Restrict(api huma.API) huma.API { return httpapi.Restrict(api, Operations, errDisabled) }
