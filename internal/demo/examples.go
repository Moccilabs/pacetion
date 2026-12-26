package demo

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Moccilabs/pacetion/internal/platform/authz"
	"github.com/Moccilabs/pacetion/internal/platform/event"
)

// Projects creates the projects and labels of a demo, by the same rules as anyone who does it by hand.
type Projects interface {
	AddProject(ctx context.Context, actor authz.Actor, name, identifier, description string, leadID uuid.UUID) (uuid.UUID, error)
	AddLabel(ctx context.Context, actor authz.Actor, group, name, color string) (uuid.UUID, error)
	// StatusIDs returns the statuses of a project in their order.
	StatusIDs(ctx context.Context, workspaceID, projectID uuid.UUID) ([]uuid.UUID, error)
}

// Cycles does the same for cycles.
type Cycles interface {
	AddCycle(ctx context.Context, actor authz.Actor, projectID uuid.UUID, name, description string, startsOn, endsOn time.Time, leadID uuid.UUID) (uuid.UUID, error)
}

// Items does the same for work items and their comments.
type Items interface {
	AddItems(ctx context.Context, actor authz.Actor, projectID uuid.UUID, items []Item) ([]uuid.UUID, error)
	AddComment(ctx context.Context, actor authz.Actor, itemID uuid.UUID, text string) error
}

// Item is a work item to create.
type Item struct {
	Title, Description string
	StatusID           uuid.UUID
	Priority           string
	AssigneeID         *uuid.UUID
	LabelIDs           []uuid.UUID
	DueDate            *time.Time
	Estimate           *int32
	ParentID, CycleID  *uuid.UUID
}

// The people of the example team. Nobody can sign in as one of them. The owner is one of them too, so
// that the settings of the workspace are closed to the visitor.
const (
	maya    = "Maya Anand"
	alex    = "Alex Lindqvist"
	jonas   = "Jonas Dietrich"
	priya   = "Priya Raman"
	ben     = "Ben Kowalski"
	sofia   = "Sofia Moreno"
	visitor = "Demo Visitor"
)

var team = []struct {
	name, title string
	role        authz.Role
}{
	{maya, "Head of product", authz.Owner},
	{alex, "Backend engineer", authz.Admin},
	{jonas, "Frontend engineer", authz.Member},
	{priya, "Product designer", authz.Member},
	{ben, "Operations", authz.Member},
	{sofia, "Marketing", authz.Member},
	{visitor, "", authz.Member},
}

// The places of the statuses that every project starts with.
const (
	backlog = iota
	notStarted
	workingOn
	completed
)

type exampleLabel struct{ group, name, color string }

var exampleLabels = []exampleLabel{
	{"area", "Design", "chart-5"},
	{"area", "Frontend", "chart-1"},
	{"area", "Backend", "chart-1"},
	{"area", "Integrations", "chart-2"},
	{"area", "Docs", "chart-3"},
	{"area", "Analytics", "chart-3"},
	{"area", "Ops", "muted-foreground"},
	{"area", "Marketing", "chart-2"},
	{"type", "Bug", "destructive"},
	{"type", "Feature", "chart-1"},
}

type exampleComment struct {
	by string
	// text can mention people by their name in braces.
	text string
}

// exampleItem describes a work item. Days are counted from today, so that a demo never looks old.
type exampleItem struct {
	title, description string
	status             int
	priority           string
	assignee           string // empty for nobody
	labels             []string
	due                int // days from today
	noDue              bool
	estimate           int32
	cycle              int // the place in the cycles of the project, from 1 on, or 0 for none
	subTasks           []exampleItem
	comments           []exampleComment
}

type exampleCycle struct {
	name, description string
	starts, ends      int // days from today
}

type exampleProject struct {
	name, identifier, description, lead string
	cycles                              []exampleCycle
	items                               []exampleItem
}

// examples is what a visitor finds. The first project is the one whose board opens.
var examples = []exampleProject{
	{
		name: "Website", identifier: "WEB", lead: maya,
		description: "The new website and the app behind it.",
		cycles: []exampleCycle{
			{"Sprint 14", "Make the first visit calm: loading, empty and error states.", -5, 8},
			{"Sprint 15", "Shortcuts and the first integration.", 9, 22},
		},
		items: []exampleItem{
			{
				title: "Dark mode contrast audit", status: backlog, priority: "low", assignee: maya, labels: []string{"Design"}, due: 10, estimate: 3,
				description: "Check every text against its background in dark mode.\nThe goal is a contrast of at least 4.5 to 1.",
				comments:    []exampleComment{{priya, "The muted text on cards is the worst case. I would start there."}},
			},
			{
				title: "Export work items to CSV", status: backlog, priority: "medium", assignee: alex, labels: []string{"Backend", "Feature"}, due: 13, estimate: 5,
				description: "Several customers want to open their lists in a spreadsheet.",
			},
			{
				title: "Onboarding empty state", status: notStarted, priority: "medium", assignee: jonas, labels: []string{"Design"}, due: 4, estimate: 3, cycle: 1,
				description: "A new project looks broken while it is empty. Say what belongs here, and offer the first step.",
				comments: []exampleComment{
					{priya, "The drawings are ready. One picture, one sentence, one button."},
					{jonas, "Thanks, I will pick this up after the loading states."},
				},
			},
			{
				title: "Slack integration settings page", status: notStarted, priority: "low", assignee: alex, labels: []string{"Integrations"}, due: 8, estimate: 8, cycle: 2,
			},
			{
				title: "Keyboard shortcuts cheat sheet", status: notStarted, priority: "low", assignee: visitor, labels: []string{"Frontend", "Docs"}, due: 6, estimate: 2, cycle: 1,
				description: "One page that lists every shortcut, and opens with the question mark.",
				subTasks: []exampleItem{
					{title: "List all shortcuts", status: notStarted, priority: "low", assignee: visitor, due: 3, estimate: 1, cycle: 1},
					{title: "Draw the overlay", status: notStarted, priority: "low", assignee: priya, due: 5, estimate: 1, cycle: 1},
				},
			},
			{
				title: "Loading state guidelines for empty and error screens", status: workingOn, priority: "high", assignee: priya, labels: []string{"Design", "Frontend"}, due: 1, estimate: 5, cycle: 1,
				description: "Every screen handles these states in its own way. Write down one way for all of them.",
				subTasks: []exampleItem{
					{title: "Collect the states that exist today", status: completed, priority: "medium", assignee: priya, due: -2, estimate: 1, cycle: 1},
					{title: "Write the guidelines", status: workingOn, priority: "high", assignee: priya, due: 1, estimate: 2, cycle: 1},
				},
				comments: []exampleComment{
					{jonas, "Can we agree on skeletons for lists, and a spinner only for buttons?"},
					{priya, "Yes. I will add an example of both."},
				},
			},
			{
				title: "Sprint 14 capacity report", status: workingOn, priority: "medium", assignee: maya, labels: []string{"Analytics"}, due: 2, estimate: 2, cycle: 1,
				comments: []exampleComment{{ben, "Two people are away next week, so please count with a little less."}},
			},
			{
				title: "Fix avatar stack overflow in workload strip", status: workingOn, priority: "urgent", assignee: jonas, labels: []string{"Bug", "Frontend"}, due: -1, estimate: 2, cycle: 1,
				description: "With more than eight people, the pictures cover the numbers next to them.",
				comments: []exampleComment{
					{maya, "This is on the first screen that new customers see. {" + jonas + "}, can it go first?"},
					{jonas, "On it. It only happens on narrow windows."},
				},
			},
			{
				title: "New landing page copy", status: completed, priority: "high", assignee: sofia, labels: []string{"Marketing"}, due: -4, estimate: 3, cycle: 1,
				comments: []exampleComment{{maya, "Reads well. Published this morning."}},
			},
			{
				title: "Compress images on upload", status: completed, priority: "medium", assignee: alex, labels: []string{"Backend"}, due: -3, estimate: 3, cycle: 1,
			},
		},
	},
	{
		name: "Mobile app", identifier: "APP", lead: jonas,
		description: "The companion app for iOS and Android.",
		cycles:      []exampleCycle{{"Beta 2", "What the testers asked for most.", -3, 10}},
		items: []exampleItem{
			{title: "Offline mode for work items", status: backlog, priority: "medium", labels: []string{"Feature"}, noDue: true, estimate: 13},
			{title: "Push notifications", status: notStarted, priority: "high", assignee: alex, labels: []string{"Backend", "Feature"}, due: 7, estimate: 8, cycle: 1},
			{title: "App crashes when the keyboard opens", status: workingOn, priority: "urgent", assignee: jonas, labels: []string{"Bug"}, due: 1, estimate: 3, cycle: 1},
			{title: "Swipe to change the status", status: workingOn, priority: "medium", assignee: priya, labels: []string{"Design", "Feature"}, due: 5, estimate: 5, cycle: 1},
			{title: "Invite the first 50 testers", status: completed, priority: "medium", assignee: sofia, labels: []string{"Marketing"}, due: -2, estimate: 1, cycle: 1},
		},
	},
	{
		name: "Company operations", identifier: "OPS", lead: ben,
		description: "Everything that keeps the company running.",
		items: []exampleItem{
			{title: "Compare laptop suppliers", status: backlog, priority: "low", assignee: ben, labels: []string{"Ops"}, due: 20},
			{title: "Plan the team offsite", status: notStarted, priority: "medium", assignee: sofia, labels: []string{"Ops"}, due: 15},
			{title: "Hiring pipeline review", status: workingOn, priority: "high", assignee: ben, labels: []string{"Ops"}, due: 3},
			{title: "Renew the office lease", status: completed, priority: "high", assignee: maya, labels: []string{"Ops"}, due: -6},
		},
	},
}

// welcome is what tells the visitor that others are at work here: something in the inbox, as they
// would have it in a team of their own.
var welcome = []struct {
	item string // the title of a work item of the first project
	exampleComment
}{
	{"Keyboard shortcuts cheat sheet", exampleComment{maya, "Good idea. Please leave some room for the shortcuts of the board."}},
	{"Onboarding empty state", exampleComment{priya, "{" + visitor + "}, you see this with fresh eyes. What would you look for first?"}},
}

// plan is everything about a demo that is known before it exists.
type plan struct {
	workspace Workspace
	visitor   Person
	byName    map[string]Person
	today     time.Time
}

func newPlan(timezone string) (*plan, error) {
	id, err := uuid.NewV7()
	if err != nil {
		return nil, err
	}
	place, err := time.LoadLocation(timezone)
	if err != nil {
		return nil, err
	}
	now := time.Now().In(place)
	p := &plan{
		workspace: Workspace{ID: id, Name: "Acme", Slug: "acme-" + newSuffix(), Timezone: timezone},
		byName:    map[string]Person{},
		today:     time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC),
	}
	for _, member := range team {
		id, err := uuid.NewV7()
		if err != nil {
			return nil, err
		}
		first, _, _ := strings.Cut(strings.ToLower(member.name), " ")
		person := Person{ID: id, Name: member.name, Title: member.title, Role: member.role, Email: first + "@" + p.workspace.Slug + "." + Domain}
		p.workspace.People = append(p.workspace.People, person)
		p.byName[member.name] = person
	}
	p.visitor = p.byName[visitor]
	return p, nil
}

func (p *plan) ids() []uuid.UUID {
	ids := make([]uuid.UUID, len(p.workspace.People))
	for n, person := range p.workspace.People {
		ids[n] = person.ID
	}
	return ids
}

func (p *plan) actor(name string) authz.Actor {
	return authz.Actor{UserID: p.byName[name].ID, WorkspaceID: p.workspace.ID, Role: p.byName[name].Role}
}

func (p *plan) day(offset int) time.Time { return p.today.AddDate(0, 0, offset) }

// text puts mentions in the place of names in braces.
func (p *plan) text(s string) string {
	for name, person := range p.byName {
		s = strings.ReplaceAll(s, "{"+name+"}", "<@"+person.ID.String()+">")
	}
	return s
}

// fill creates the examples, and returns the identifier of the project to open first. Nobody hears of
// any of it, except the visitor of the little in welcome.
func (s *Service) fill(ctx context.Context, p *plan) (project string, err error) {
	quiet := event.Quietly(ctx)
	labels := map[string]uuid.UUID{}
	for _, label := range exampleLabels {
		if labels[label.name], err = s.modules.Projects.AddLabel(quiet, p.actor(maya), label.group, label.name, label.color); err != nil {
			return "", fmt.Errorf("label %s: %w", label.name, err)
		}
	}
	var items map[string]uuid.UUID
	for n, example := range examples {
		added, err := s.addProject(quiet, p, example, labels)
		if err != nil {
			return "", fmt.Errorf("project %s: %w", example.name, err)
		}
		if n == 0 {
			items = added
		}
	}
	for _, comment := range welcome {
		if err := s.modules.Items.AddComment(ctx, p.actor(comment.by), items[comment.item], p.text(comment.text)); err != nil {
			return "", fmt.Errorf("comment on %s: %w", comment.item, err)
		}
	}
	return examples[0].identifier, nil
}

// addProject creates one project with its cycles, work items and comments. It returns the IDs of the
// work items by their title.
func (s *Service) addProject(ctx context.Context, p *plan, example exampleProject, labels map[string]uuid.UUID) (map[string]uuid.UUID, error) {
	lead := p.actor(example.lead)
	projectID, err := s.modules.Projects.AddProject(ctx, p.actor(maya), example.name, example.identifier, example.description, lead.UserID)
	if err != nil {
		return nil, err
	}
	statuses, err := s.modules.Projects.StatusIDs(ctx, p.workspace.ID, projectID)
	if err != nil {
		return nil, err
	}
	cycles := make([]uuid.UUID, len(example.cycles))
	for n, cycle := range example.cycles {
		if cycles[n], err = s.modules.Cycles.AddCycle(ctx, lead, projectID, cycle.name, cycle.description, p.day(cycle.starts), p.day(cycle.ends), lead.UserID); err != nil {
			return nil, fmt.Errorf("cycle %s: %w", cycle.name, err)
		}
	}
	describe := func(e exampleItem, parent *uuid.UUID) Item {
		item := Item{Title: e.title, Description: e.description, StatusID: statuses[e.status], Priority: e.priority, LabelIDs: []uuid.UUID{}, ParentID: parent}
		if e.assignee != "" {
			id := p.byName[e.assignee].ID
			item.AssigneeID = &id
		}
		for _, label := range e.labels {
			item.LabelIDs = append(item.LabelIDs, labels[label])
		}
		if !e.noDue {
			due := p.day(e.due)
			item.DueDate = &due
		}
		if e.estimate > 0 {
			item.Estimate = &e.estimate
		}
		if e.cycle > 0 {
			item.CycleID = &cycles[e.cycle-1]
		}
		return item
	}

	var top, sub []Item
	for _, e := range example.items {
		top = append(top, describe(e, nil))
	}
	ids, err := s.modules.Items.AddItems(ctx, lead, projectID, top)
	if err != nil {
		return nil, err
	}
	byTitle := map[string]uuid.UUID{}
	for n, e := range example.items {
		byTitle[e.title] = ids[n]
		for _, child := range e.subTasks {
			sub = append(sub, describe(child, &ids[n]))
		}
	}
	if len(sub) > 0 {
		if _, err := s.modules.Items.AddItems(ctx, lead, projectID, sub); err != nil {
			return nil, err
		}
	}
	for n, e := range example.items {
		for _, comment := range e.comments {
			if err := s.modules.Items.AddComment(ctx, p.actor(comment.by), ids[n], p.text(comment.text)); err != nil {
				return nil, err
			}
		}
	}
	return byTitle, nil
}
