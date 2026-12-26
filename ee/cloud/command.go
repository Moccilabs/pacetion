package cloud

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"slices"
	"strconv"
	"text/tabwriter"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Moccilabs/pacetion/ee/billing"
	"github.com/Moccilabs/pacetion/ee/cloud/store"
	"github.com/Moccilabs/pacetion/internal/platform/export"
	"github.com/Moccilabs/pacetion/internal/readmodel"
)

// Usage explains the command.
const Usage = `
Commands for the cloud:
  cloud stats [-csv]        count the workspaces that pay, and those that were still used in
                            the fourth week after signing up. It also lists reports of the
                            payment provider that somebody should look at
`

// ErrUsage means that ParseCommand has explained what is wrong.
var ErrUsage = errors.New("usage")

// ParseCommand reads the arguments after "pacetion cloud".
func ParseCommand(args []string, stderr io.Writer) (asCSV bool, err error) {
	if len(args) == 0 || args[0] != "stats" {
		fmt.Fprint(stderr, "the only command is `pacetion cloud stats`\n", Usage)
		return false, ErrUsage
	}
	flags := flag.NewFlagSet("cloud stats", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Usage = func() { fmt.Fprint(stderr, Usage) }
	flags.BoolVar(&asCSV, "csv", false, "write a CSV file")
	if flags.Parse(args[1:]) != nil {
		return false, ErrUsage
	}
	if flags.NArg() > 0 {
		fmt.Fprintf(stderr, "unexpected argument %q\n%s", flags.Arg(0), Usage)
		return false, ErrUsage
	}
	return asCSV, nil
}

// Activity knows whether workspaces are used.
type Activity func(ctx context.Context) ([]readmodel.Team, error)

// planCount says how many workspaces have a plan.
type planCount struct {
	id, name                                   string
	active, trialing, pastDue, cancelled, free int64
}

type week struct {
	monday        time.Time
	teams, active int64
}

type stats struct {
	workspaces int64
	plans      []*planCount // in the order of the file, then those that are no longer in it
	weeks      []week
	problems   []store.CloudReportProblem
}

func (s *Service) stats(ctx context.Context, activity Activity) (out stats, err error) {
	var customers []uuid.UUID
	if err := s.DB.InGlobal(ctx, func(tx pgx.Tx) error {
		q := store.New(tx)
		if out.workspaces, err = q.CountWorkspaces(ctx); err != nil {
			return err
		}
		if customers, err = q.ListPayingWorkspaces(ctx); err != nil {
			return err
		}
		out.problems, err = q.ListProblems(ctx)
		return err
	}); err != nil {
		return out, err
	}
	count := func(p Plan) *planCount {
		if n := slices.IndexFunc(out.plans, func(c *planCount) bool { return c.id == p.ID }); n >= 0 {
			return out.plans[n]
		}
		out.plans = append(out.plans, &planCount{id: p.ID, name: p.Name})
		return out.plans[len(out.plans)-1]
	}
	for _, p := range s.Config.Plans.list {
		count(p)
	}
	free := count(s.Config.Plans.free)
	free.free = out.workspaces
	for _, id := range customers {
		if err := s.DB.InWorkspace(ctx, id, func(tx pgx.Tx) error {
			row, err := load(ctx, tx, id)
			if err != nil {
				return err
			}
			now, err := s.currentOf(row)
			if err != nil || !now.pays {
				return err
			}
			free.free--
			c := count(now.plan)
			switch {
			case row.Status == string(billing.Trialing):
				c.trialing++
			case row.Status == string(billing.PastDue):
				c.pastDue++
			case row.CancelsAt != nil:
				c.cancelled++
			default:
				c.active++
			}
			return nil
		}); err != nil {
			return out, err
		}
	}
	teams, err := activity(ctx)
	if err != nil {
		return out, err
	}
	for _, t := range teams {
		at := t.CreatedAt.UTC()
		monday := time.Date(at.Year(), at.Month(), at.Day()-(int(at.Weekday())+6)%7, 0, 0, 0, 0, time.UTC)
		if len(out.weeks) == 0 || !out.weeks[len(out.weeks)-1].monday.Equal(monday) {
			out.weeks = append(out.weeks, week{monday: monday})
		}
		w := &out.weeks[len(out.weeks)-1]
		w.teams++
		if t.Active {
			w.active++
		}
	}
	return out, nil
}

// paying are all but the trials, which cost nothing yet: a cancelled one is paid until it ends, and an
// open payment counts for as long as the workspace keeps the plan.
func (c planCount) paying() int64 { return c.active + c.pastDue + c.cancelled }

// Stats prints the numbers. In a CSV file there is nothing else, and the reports go to stderr.
func (s *Service) Stats(ctx context.Context, activity Activity, asCSV bool, stdout, stderr io.Writer) error {
	numbers, err := s.stats(ctx, activity)
	if err != nil {
		return fmt.Errorf("count the subscriptions: %w", err)
	}
	words := stdout
	if asCSV {
		if err := writeCSV(stdout, numbers); err != nil {
			return err
		}
		words = stderr
	} else if err := writeText(stdout, numbers); err != nil {
		return err
	}
	if len(numbers.problems) > 0 {
		fmt.Fprintln(words, "\nReports of the payment provider to look at, the latest first:")
		for _, p := range numbers.problems {
			fmt.Fprintf(words, "- customer %s at %s, since %s: %s\n", p.CustomerID, p.Provider, p.FirstAt.UTC().Format(time.DateOnly), problemWords(p))
		}
	}
	return nil
}

func problemWords(p store.CloudReportProblem) string {
	switch p.Problem {
	case customerUnknown:
		return "no workspace belongs to them. Was the workspace deleted, or is another installation using the same account at the provider?"
	case productUnknown:
		return fmt.Sprintf("they pay for the product %q, which belongs to no plan in the file. Their plan has not changed", p.Detail)
	case severalSubscriptions:
		return "they have several subscriptions and pay for all of them: " + p.Detail
	}
	return p.Problem
}

func writeText(w io.Writer, s stats) error {
	var active, trialing int64
	for _, c := range s.plans {
		active += c.paying()
		trialing += c.trialing
	}
	fmt.Fprintf(w, "Active subscriptions: %d, and %d on trial, of %d workspaces\n\n", active, trialing, s.workspaces)
	table := tabwriter.NewWriter(w, 0, 0, 3, ' ', 0)
	fmt.Fprintln(table, "PLAN\tFREE\tACTIVE\tCANCELLED\tPAYMENT OPEN\tTRIAL")
	for _, c := range s.plans {
		fmt.Fprintf(table, "%s\t%d\t%d\t%d\t%d\t%d\n", c.name, c.free, c.active, c.cancelled, c.pastDue, c.trialing)
	}
	if err := table.Flush(); err != nil {
		return err
	}
	var teams, used int64
	for _, week := range s.weeks {
		teams += week.teams
		used += week.active
	}
	fmt.Fprintf(w, "\nTeams active in their 4th week: %d of %d%s\n", used, teams, share(used, teams))
	if len(s.weeks) > 0 {
		fmt.Fprintln(w)
		table = tabwriter.NewWriter(w, 0, 0, 3, ' ', 0)
		fmt.Fprintln(table, "SIGNED UP IN THE WEEK OF\tTEAMS\tACTIVE IN THEIR 4TH WEEK")
		for _, week := range s.weeks {
			fmt.Fprintf(table, "%s\t%d\t%d%s\n", week.monday.Format(time.DateOnly), week.teams, week.active, share(week.active, week.teams))
		}
		if err := table.Flush(); err != nil {
			return err
		}
	}
	_, err := fmt.Fprint(w, `
Active subscriptions are paid: they include cancelled ones until they end, and open payments for 7 days.
A team is a workspace that was created more than 28 days ago. It was active in its 4th week, days 22
to 28, if somebody created or changed a work item, its description or a comment. Times are in UTC.
The numbers of old weeks can still change, because what is deleted for good is no longer counted:
workspaces, projects and work items.
`)
	return err
}

func share(part, whole int64) string {
	if whole == 0 {
		return ""
	}
	return fmt.Sprintf(" (%.1f%%)", 100*float64(part)/float64(whole))
}

func writeCSV(w io.Writer, s stats) error {
	csv := export.NewCSV(w, ',')
	if err := csv.Header([]string{"figure", "group", "count"}); err != nil {
		return err
	}
	var problem error
	row := func(figure, group string, count int64) {
		if problem == nil {
			problem = csv.Write(export.Text(figure), export.Text(group), export.Text(strconv.FormatInt(count, 10)))
		}
	}
	for _, c := range s.plans {
		row("workspaces_free", c.id, c.free)
		row("subscriptions_active", c.id, c.active)
		row("subscriptions_cancelled", c.id, c.cancelled)
		row("subscriptions_payment_open", c.id, c.pastDue)
		row("subscriptions_trial", c.id, c.trialing)
	}
	for _, week := range s.weeks {
		row("teams", week.monday.Format(time.DateOnly), week.teams)
		row("teams_active_in_week_4", week.monday.Format(time.DateOnly), week.active)
	}
	return errors.Join(problem, csv.Flush())
}
