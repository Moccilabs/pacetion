package readmodel

import (
	"context"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/Moccilabs/pacetion/internal/platform/authz"
	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
	"github.com/Moccilabs/pacetion/internal/platform/timezone"
	"github.com/Moccilabs/pacetion/internal/readmodel/store"
)

// maxTeam is how many people an overview lists.
const maxTeam = 100

type projectOverviewInput struct {
	Slug     string `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
	Project  string `path:"project" maxLength:"200" doc:"The ID of the project, or any identifier that it has or had."`
	Timezone string `query:"timezone" maxLength:"100" example:"Asia/Jakarta" doc:"Where the reader is, an IANA name. It only counts for people who have not chosen a timezone in their profile; without it, that of the workspace applies."`
}

type shareBody struct {
	Count   int `json:"count"`
	Percent int `json:"percent" minimum:"0" maximum:"100"`
}

type teamMemberBody struct {
	UserID uuid.UUID `json:"user_id"`
	Name   string    `json:"name"`
	Title  string    `json:"title" doc:"A job title, or empty. Guests do not get it."`
	IsLead bool      `json:"is_lead"`
}

type projectOverviewBody struct {
	Total       int              `json:"total" doc:"How many work items the project has, without archived ones. Each of them counts in exactly one of the four parts, and unless there are none, the percentages add up to 100."`
	Completed   shareBody        `json:"completed" doc:"Those with a status of the category done, also late ones."`
	InProgress  shareBody        `json:"in_progress"`
	NotStarted  shareBody        `json:"not_started"`
	Overdue     shareBody        `json:"overdue" doc:"Those that were due before today, where the reader is, and are not completed. They are not counted as in progress or not started."`
	Members     []teamMemberBody `json:"members" nullable:"false" doc:"Everyone who sees the project, the lead first. At most 100."`
	MemberTotal int              `json:"member_total"`
}

type projectOverviewOutput struct {
	Body projectOverviewBody
}

func (s *Service) registerOverview(members huma.API) {
	huma.Register(members, huma.Operation{
		OperationID: "get-project-overview", Method: http.MethodGet, Path: "/projects/{project}/overview", Tags: []string{"Projects"},
		Summary: "Get the progress of a project", Description: "How far its work items are, and who is in it.",
		Errors: []int{http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *projectOverviewInput) (*projectOverviewOutput, error) {
		body, err := s.projectOverview(ctx, httpapi.CurrentActor(ctx), in)
		return &projectOverviewOutput{Body: body}, err
	})
}

func (s *Service) projectOverview(ctx context.Context, actor authz.Actor, in *projectOverviewInput) (body projectOverviewBody, err error) {
	var progress store.CountProgressRow
	var team []store.ListTeamRow
	err = s.db.InWorkspace(ctx, actor.WorkspaceID, func(tx pgx.Tx) error {
		q := store.New(tx)
		p, err := findProject(ctx, q, actor, in.Project)
		if err != nil {
			return err
		}
		zones, err := q.GetTimezones(ctx, store.GetTimezonesParams{UserID: actor.UserID, WorkspaceID: actor.WorkspaceID})
		if err != nil {
			return err
		}
		today := todayIn(time.Now(), zones.OfUser, in.Timezone, zones.OfWorkspace)
		if progress, err = q.CountProgress(ctx, store.CountProgressParams{WorkspaceID: actor.WorkspaceID, ProjectID: p.ID, Today: pgtype.Date{Time: today, Valid: true}}); err != nil {
			return err
		}
		team, err = q.ListTeam(ctx, store.ListTeamParams{
			WorkspaceID: actor.WorkspaceID, ProjectID: p.ID, AllRoles: authz.RolesWith(authz.ProjectView), OpenRoles: authz.RolesWith(authz.ProjectViewOpen), MaxRows: maxTeam,
		})
		return err
	})
	if err != nil {
		return body, err
	}
	counts := []int{int(progress.Completed), int(progress.InProgress), int(progress.NotStarted), int(progress.Overdue)}
	percent := percentages(counts)
	share := func(n int) shareBody { return shareBody{Count: counts[n], Percent: percent[n]} }
	body = projectOverviewBody{
		Total: int(progress.Total), Completed: share(0), InProgress: share(1), NotStarted: share(2), Overdue: share(3), Members: make([]teamMemberBody, len(team)),
	}
	titles := authz.Can(actor, authz.MemberView, authz.Resource{WorkspaceID: actor.WorkspaceID})
	for n, person := range team {
		body.MemberTotal = int(person.Total)
		body.Members[n] = teamMemberBody{UserID: person.UserID, Name: person.Name, IsLead: person.Leads}
		if titles {
			body.Members[n].Title = person.Title
		}
	}
	return body, nil
}

// todayIn returns the day that it is in the first of the timezones which exists, as the start of
// that day in UTC. Without any, it is the day in UTC.
func todayIn(now time.Time, zones ...string) time.Time { return dayIn(now, firstZone(zones...)) }

// firstZone returns the first of the timezones which exists, or UTC.
func firstZone(zones ...string) *time.Location {
	for _, zone := range zones {
		if !timezone.Valid(zone) {
			continue
		}
		if found, err := time.LoadLocation(zone); err == nil {
			return found
		}
	}
	return time.UTC
}

func dayIn(now time.Time, zone *time.Location) time.Time {
	year, month, day := now.In(zone).Date()
	return time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
}

// percentages turns counts into whole percentages that add up to 100. All are rounded down, and
// those that lost most get what is missing. The first one stays rounded down, as in the list of
// projects: it says how much is done, and 100 means all.
func percentages(counts []int) []int {
	total := 0
	for _, count := range counts {
		total += count
	}
	percent := make([]int, len(counts))
	if total == 0 {
		return percent
	}
	missing, lost := 100, make([]int, len(counts))
	for n, count := range counts {
		percent[n], lost[n] = 100*count/total, 100*count%total
		missing -= percent[n]
	}
	// What the first one lost is less than 1, so there are enough others that lost something.
	for ; missing > 0; missing-- {
		most := 1
		for n := range lost {
			if n > 0 && lost[n] > lost[most] {
				most = n
			}
		}
		percent[most]++
		lost[most] = 0
	}
	return percent
}
