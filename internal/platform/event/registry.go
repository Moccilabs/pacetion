package event

import (
	"slices"
	"strings"
)

// Kind is what is decided about a type of event before one happens. Every type has to be in the
// registry: a test fails for one that nobody has decided about.
type Kind struct {
	// Audited says whether a Recorder gets the event: it changes who may do what, a setting that
	// others rely on, or the security of an account or of the installation. Work itself, such as
	// work items, their files, labels and statuses, cycles, pages and views, is not audited.
	Audited bool
	// Fields names everything that Changes can hold, separated by spaces.
	Fields string
	// Secret names those of the fields whose values nobody may read. That they changed is all that
	// is ever stored.
	Secret string
}

// IsSecret tells whether the values of a field must not be stored. A field that is not in the
// registry counts as one, because nobody has said that it is none.
func (k Kind) IsSecret(field string) bool {
	return slices.Contains(strings.Fields(k.Secret), field) || !slices.Contains(strings.Fields(k.Fields), field)
}

const (
	projectFields  = "name identifier description lead_id visibility"
	statusFields   = "name category color"
	labelFields    = "group name description color"
	workItemFields = "title status_id priority assignee_id assignee_text label_ids due_date estimate document_id parent_id cycle_id rank"
	cycleFields    = "name description starts_on ends_on lead_id"
	viewFields     = "name visibility settings"
	fileFields     = "attachment_id file_name comment_id"
	importFields   = "file_name row_count created_count left_out_count"
	signInFields   = "method reason"
	pullFields     = "pull_request_id repository number state"
)

var workspaceKinds = map[Type]Kind{
	WorkspaceCreated:  {Audited: true, Fields: "name slug"},
	WorkspaceUpdated:  {Audited: true, Fields: "name slug description timezone week_start logo_id"},
	WorkspaceArchived: {Audited: true, Fields: "archived_at"},
	WorkspaceRestored: {Audited: true, Fields: "archived_at"},
	BillingChanged:    {Audited: true, Fields: "plan status"},

	InviteCreated:   {Audited: true, Fields: "email role"},
	InviteRevoked:   {Audited: true, Fields: "email role"},
	InviteExpired:   {Audited: true, Fields: "expires_at"},
	JoinLinkCreated: {Audited: true, Fields: "expires_at"},
	JoinLinkRevoked: {Audited: true},

	MemberJoined:      {Audited: true, Fields: "role via"},
	MemberRoleChanged: {Audited: true, Fields: "role"},
	MemberRemoved:     {Audited: true, Fields: "role"},

	ProjectCreated:           {Audited: true, Fields: projectFields},
	ProjectUpdated:           {Audited: true, Fields: projectFields},
	ProjectArchived:          {Audited: true, Fields: "archived_at"},
	ProjectRestored:          {Audited: true, Fields: "archived_at"},
	ProjectDeleted:           {Audited: true, Fields: "identifier"},
	ProjectStatusesReordered: {Fields: "status_ids"},
	ProjectMemberAdded:       {Audited: true},
	ProjectMemberRemoved:     {Audited: true},
	ProjectStatusCreated:     {Fields: statusFields},
	ProjectStatusUpdated:     {Fields: statusFields},
	ProjectStatusDeleted:     {Fields: statusFields + " replacement_id"},

	LabelCreated: {Fields: labelFields},
	LabelUpdated: {Fields: labelFields},
	LabelDeleted: {Fields: labelFields},

	WorkItemCreated:        {Fields: workItemFields},
	WorkItemUpdated:        {Fields: workItemFields},
	WorkItemArchived:       {Fields: "archived_at"},
	WorkItemRestored:       {Fields: "archived_at"},
	WorkItemDeleted:        {Fields: "code"},
	WorkItemMentioned:      {Fields: "mentioned_ids"},
	WorkItemSubTaskAdded:   {Fields: "work_item_id"},
	WorkItemSubTaskRemoved: {Fields: "work_item_id"},
	WorkItemLinked:         {Fields: "work_item_id"},
	WorkItemUnlinked:       {Fields: "work_item_id"},
	CommentCreated:         {Fields: "comment_id mentioned_ids attachment_ids"},
	CommentUpdated:         {Fields: "comment_id mentioned_ids attachment_ids"},
	CommentDeleted:         {Fields: "comment_id mentioned_ids attachment_ids"},
	AttachmentAdded:        {Fields: fileFields},
	AttachmentRemoved:      {Fields: fileFields},
	DocumentUpdated:        {Fields: "document_id document_version"},

	CycleCreated:   {Fields: cycleFields},
	CycleUpdated:   {Fields: cycleFields},
	CycleDeleted:   {Fields: cycleFields},
	CycleCompleted: {Fields: "completed_at moved_to_id"},

	ViewCreated: {Fields: viewFields},
	ViewUpdated: {Fields: viewFields},
	ViewDeleted: {Fields: viewFields},

	PageCreated:   {Fields: "title"},
	PageUpdated:   {Fields: "title"},
	PageMoved:     {Fields: "parent_id rank"},
	PageArchived:  {Fields: "archived_at page_ids"},
	PageRestored:  {Fields: "archived_at page_ids parent_id"},
	PageDeleted:   {},
	PageMentioned: {Fields: "mentioned_ids"},

	ImportStarted:   {Fields: importFields},
	ImportCompleted: {Fields: importFields},
	ImportFailed:    {Fields: importFields},

	ExportStarted:   {Audited: true},
	ExportCompleted: {Audited: true, Fields: "project_count work_item_count"},
	ExportFailed:    {Audited: true, Fields: "failure"},

	IntegrationConnected: {Audited: true, Fields: "provider account app_id"},
	IntegrationUpdated: {
		Audited: true, Fields: "app_id private_key webhook_secret bot_token repository project_id opened_status_id merged_status_id closed_status_id",
		Secret: "private_key webhook_secret bot_token",
	},
	IntegrationDisconnected: {Audited: true, Fields: "provider account"},
	IntegrationSynced:       {Fields: "provider"},

	// What a pull request does is work.
	PullRequestLinked:   {Fields: pullFields},
	PullRequestUpdated:  {Fields: pullFields},
	PullRequestUnlinked: {Fields: pullFields},
}

var instanceKinds = map[InstanceType]Kind{
	FirstAccountCreated:   {},
	FirstWorkspaceCreated: {},
	LicenseInstalled:      {Audited: true, Fields: "key valid_until features", Secret: "key"},
	// What says how the installation is protected is as good as a secret.
	SAMLSettingsChanged: {Audited: true, Fields: "metadata metadata_url id_attribute session_hours enabled required", Secret: "metadata metadata_url id_attribute"},
	PaymentReceived:     {},
	PaymentRefunded:     {},
	LicenseKeyMade:      {},
}

var accountKinds = map[AccountType]Kind{
	SignedIn:          {Audited: true, Fields: signInFields},
	SignInFailed:      {Audited: true, Fields: signInFields},
	PasswordChanged:   {Audited: true, Fields: "password method", Secret: "password"},
	PasswordRefused:   {Audited: true, Fields: signInFields},
	SessionsEnded:     {Audited: true, Fields: "reason count"},
	IdentityConnected: {Audited: true, Fields: "method"},
	AccountClosed:     {Audited: true, Fields: "reason"},
	AccountReopened:   {Audited: true},
	EmailChanged:      {Audited: true, Fields: "email"},
}

// Kinds returns the whole registry, by the name of the type.
func Kinds() map[string]Kind {
	all := map[string]Kind{}
	for t, kind := range workspaceKinds {
		all[string(t)] = kind
	}
	for t, kind := range instanceKinds {
		all[string(t)] = kind
	}
	for t, kind := range accountKinds {
		all[string(t)] = kind
	}
	return all
}

// stored returns the changes as they go into the database, also when somebody published a secret.
func (k Kind) stored(changes map[string]Change) map[string]Change {
	safe := make(map[string]Change, len(changes))
	for field, change := range changes {
		if slices.Contains(strings.Fields(k.Secret), field) {
			change = Change{}
		}
		safe[field] = change
	}
	return safe
}

// recorded returns the changes for a Recorder, where Change.Secret stands for the values that
// must not be stored.
func (k Kind) recorded(changes map[string]Change) map[string]Change {
	safe := make(map[string]Change, len(changes))
	for field, change := range changes {
		if k.IsSecret(field) {
			change = Change{Secret: true}
		}
		safe[field] = change
	}
	return safe
}
