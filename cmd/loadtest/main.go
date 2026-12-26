// Command loadtest lets many people read the workspace that e2e/load.sql creates, and measures
// how long the answers take. Run it with `make load`.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

type config struct {
	url      string
	people   int
	duration time.Duration
	pause    time.Duration
	limit    time.Duration
}

func main() {
	var c config
	flag.StringVar(&c.url, "url", "http://127.0.0.1:18492", "address of the installation")
	flag.IntVar(&c.people, "people", 50, "how many people read at the same time, at most 50")
	flag.DurationVar(&c.duration, "duration", time.Minute, "how long they read")
	flag.DurationVar(&c.pause, "pause", time.Second, "how long someone waits on average before the next page")
	flag.DurationVar(&c.limit, "limit", 500*time.Millisecond, "the highest p95 that is allowed")
	flag.Parse()
	if err := run(context.Background(), c, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "loadtest:", err)
		os.Exit(1)
	}
}

// run returns an error if something went wrong or the p95 is above the limit.
func run(ctx context.Context, c config, out io.Writer) error {
	people := make([]*person, c.people)
	for n := range people {
		p, err := arrive(ctx, c.url, n)
		if err != nil {
			return fmt.Errorf("person %d cannot start: %w", n, err)
		}
		people[n] = p
	}
	// An open page also listens for changes.
	listening, stop := context.WithCancel(ctx)
	defer stop()
	for _, p := range people {
		go p.listen(listening)
	}

	end := time.Now().Add(c.duration)
	var wg sync.WaitGroup
	for _, p := range people {
		wg.Go(func() {
			time.Sleep(rand.N(c.pause + 1)) // nobody starts at the same moment
			for time.Now().Before(end) {
				p.open(ctx)
				time.Sleep(c.pause/2 + rand.N(c.pause+1))
			}
		})
	}
	wg.Wait()

	var all []sample
	for _, p := range people {
		all = append(all, p.samples...)
	}
	return report(out, c, all)
}

// sample is one answer. A failure also counts with the time it took.
type sample struct {
	kind string
	took time.Duration
	err  error
}

// percentile returns the value that so many percent of the sorted times do not exceed.
func percentile(sorted []time.Duration, percent int) time.Duration {
	if len(sorted) == 0 {
		return 0
	}
	return sorted[(len(sorted)*percent+99)/100-1]
}

// report prints one line per kind of read and one for all of them. Each of them has to keep the
// limit, so that a fast kind does not hide a slow one.
func report(out io.Writer, c config, samples []sample) error {
	times := map[string][]time.Duration{}
	failed := map[string]int{}
	var problems []error
	for _, s := range samples {
		for _, kind := range []string{s.kind, total} {
			times[kind] = append(times[kind], s.took)
			if s.err != nil {
				failed[kind]++
			}
		}
		if s.err != nil && len(problems) < 5 {
			problems = append(problems, s.err)
		}
	}
	fmt.Fprintf(out, "%d people read for %s, with about %s between two pages\n\n", c.people, c.duration, c.pause)
	fmt.Fprintf(out, "%-14s %8s %8s %8s %8s %8s\n", "Read", "requests", "failed", "p50 ms", "p95 ms", "max ms")
	var slow []string
	for _, kind := range append(slices.Clone(kinds), total) {
		sorted := times[kind]
		slices.Sort(sorted)
		p95 := percentile(sorted, 95)
		fmt.Fprintf(out, "%-14s %8d %8d %8d %8d %8d\n", kind, len(sorted), failed[kind], percentile(sorted, 50).Milliseconds(), p95.Milliseconds(), percentile(sorted, 100).Milliseconds())
		if p95 > c.limit {
			slow = append(slow, kind)
		}
		if len(sorted) == 0 {
			problems = append(problems, fmt.Errorf("nobody read %s", kind))
		}
	}
	if failed[total] > 0 {
		problems = append(problems, fmt.Errorf("%d of %d requests failed", failed[total], len(samples)))
	}
	if len(slow) > 0 {
		problems = append(problems, fmt.Errorf("the p95 of %s is above %s", strings.Join(slow, ", "), c.limit))
	}
	return errors.Join(problems...)
}

const total = "total"

// kinds are the reads that the report tells apart.
var kinds = []string{"home", "your work", "projects", "overview", "list", "board", "filters", "title search", "search", "detail", "activity"}

// person is someone with a session who reads one page after the other.
type person struct {
	client  *http.Client
	base    string // of the workspace
	token   string
	random  *rand.Rand
	project []project
	mu      sync.Mutex
	samples []sample
}

type project struct {
	ID         string `json:"id"`
	Identifier string `json:"identifier"`
	ItemCount  int    `json:"item_count"`
	statuses   []string
}

// arrive looks up the projects of person n. The tokens are those of e2e/load.sql.
func arrive(ctx context.Context, address string, n int) (*person, error) {
	p := &person{
		client: &http.Client{Timeout: 30 * time.Second, Transport: &http.Transport{MaxIdleConnsPerHost: 8}},
		base:   strings.TrimSuffix(address, "/") + "/api/v1/workspaces/load",
		token:  "load-test-" + strconv.Itoa(n),
		random: rand.New(rand.NewPCG(1, uint64(n))),
	}
	var list struct{ Items []project }
	if err := p.get(ctx, "/projects?limit=100", &list); err != nil {
		return nil, err
	}
	for _, found := range list.Items {
		var statuses struct{ Items []struct{ ID string } }
		if err := p.get(ctx, "/projects/"+found.ID+"/statuses", &statuses); err != nil {
			return nil, err
		}
		for _, status := range statuses.Items {
			found.statuses = append(found.statuses, status.ID)
		}
		if found.ItemCount > 0 && len(found.statuses) > 0 {
			p.project = append(p.project, found)
		}
	}
	if len(p.project) == 0 {
		return nil, errors.New("there is no project with work items")
	}
	return p, nil
}

func (p *person) request(ctx context.Context, path string) (*http.Response, error) {
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, p.base+path, nil)
	if err != nil {
		return nil, err
	}
	r.AddCookie(&http.Cookie{Name: "pacetion_session", Value: p.token})
	return p.client.Do(r)
}

// get reads the whole answer, and decodes it into out unless that is nil.
func (p *person) get(ctx context.Context, path string, out any) error {
	answer, err := p.request(ctx, path)
	if err != nil {
		return err
	}
	defer answer.Body.Close()
	body, err := io.ReadAll(answer.Body)
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	if answer.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: status %d: %.200s", path, answer.StatusCode, body)
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(body, out)
}

// listen keeps the connection open that tells a page of changes. It is not measured.
func (p *person) listen(ctx context.Context) {
	client := http.Client{Transport: p.client.Transport} // without a timeout
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, p.base+"/events", nil)
	if err != nil {
		return
	}
	r.AddCookie(&http.Cookie{Name: "pacetion_session", Value: p.token})
	if answer, err := client.Do(r); err == nil {
		_, _ = io.Copy(io.Discard, answer.Body)
		answer.Body.Close()
	}
}

// read measures one request, from sending it until the whole answer is there.
func (p *person) read(ctx context.Context, kind, path string, out any) {
	start := time.Now()
	err := p.get(ctx, path, out)
	took := time.Since(start)
	p.mu.Lock()
	defer p.mu.Unlock()
	p.samples = append(p.samples, sample{kind: kind, took: took, err: err})
}

// together sends requests side by side, like a browser does for one page.
func (p *person) together(ctx context.Context, kind string, paths ...string) {
	var wg sync.WaitGroup
	for _, path := range paths {
		wg.Go(func() { p.read(ctx, kind, path, nil) })
	}
	wg.Wait()
}

// somewhere picks a project. The more work items it has, the more often people are in it.
func (p *person) somewhere() project {
	items := 0
	for _, at := range p.project {
		items += at.ItemCount
	}
	chance := p.random.IntN(items)
	for _, at := range p.project {
		if chance -= at.ItemCount; chance < 0 {
			return at
		}
	}
	panic("unreachable")
}

// open reads what one page of the web app loads on a computer. A phone asks for a few numbers more.
func (p *person) open(ctx context.Context) {
	at := p.somewhere()
	in := "/projects/" + at.ID
	// The sidebar of every page says how much is still open.
	zone := "timezone=Asia/Jakarta"
	open := "/your-work/groups?list=assigned&completed=false&" + zone
	switch chance := p.random.IntN(120); {
	case chance >= 110:
		within := zone + "&within=" + pick(p, "last_7_days", "last_7_days", "last_30_days", "all_time")
		p.together(ctx, "home", "/home?"+within, "/home/team?"+within, "/home/activity?show="+pick(p, "all", "all", "mentions", "comments")+"&limit=5", open)
	case chance >= 100:
		filter := "list=" + pick(p, "assigned", "assigned", "created", "subscribed") + pick(p, "&completed=false", "&completed=true&within=last_30_days") + "&" + zone
		paths := []string{open}
		if groups := "/your-work/groups?" + filter; groups != open {
			paths = append(paths, groups)
		}
		for _, due := range []string{"overdue", "later", pick(p, "none", "this_week", "completed")} {
			paths = append(paths, "/your-work?"+filter+"&limit=50&due="+due)
		}
		p.together(ctx, "your work", paths...)
	case chance < 10:
		p.together(ctx, "projects", "/projects?limit=100", open)
	case chance < 20:
		p.together(ctx, "overview", in+"/overview?"+zone, open)
	case chance < 40:
		p.list(ctx, "list", in, at.statuses[p.random.IntN(len(at.statuses))], "", open)
	case chance < 52:
		paths := []string{open, in + "/work-item-groups?group_by=status"}
		for _, status := range at.statuses {
			paths = append(paths, in+"/work-items?group_by=status&sort=manual&limit=30&group="+status)
		}
		p.together(ctx, "board", paths...)
	case chance < 62:
		filter := pick(p, "&priority=high,urgent", "&completed=false", "&assignee=none", "&priority=medium&completed=false")
		p.list(ctx, "filters", in, at.statuses[p.random.IntN(len(at.statuses))], filter, open)
	case chance < 67:
		text := url.QueryEscape(pick(p, "broken", "slow list", "invoice", "Fix the", "avatar on phones", "dark theme", "nothing has this"))
		p.list(ctx, "title search", in, at.statuses[p.random.IntN(len(at.statuses))], "&title="+text, open)
	case chance < 77:
		// Somebody searches on a page that is open already. The palette asks while someone types: words that are in many work items, in titles,
		// descriptions and comments or spread over them, a code, and what nobody has written.
		text := pick(p, "broken", "Fix the", "avatar phones", "invoice migration", "contrast dark theme", "header laptop", "the error only shows up with more than one tab",
			"customers", "nothing has this", at.Identifier+"-12", "2026")
		for _, typed := range []string{text[:len(text)/2+1], text} {
			p.read(ctx, "search", "/work-items/search?limit=20&search="+url.QueryEscape(typed), nil)
		}
	default:
		var wg sync.WaitGroup
		defer wg.Wait()
		wg.Go(func() { p.read(ctx, "detail", open, nil) })
		// The archived ones have the highest numbers, so all of these are there.
		var found struct {
			Item struct{ ID string } `json:"work_item"`
		}
		p.read(ctx, "detail", "/work-items/"+at.Identifier+"-"+strconv.Itoa(1+p.random.IntN(at.ItemCount))+"/details", &found)
		if found.Item.ID == "" {
			return // a failure, which is counted
		}
		item := "/work-items/" + found.Item.ID
		wg.Go(func() {
			p.together(ctx, "detail", "/documents/work_item/"+found.Item.ID, item+"/links?limit=100",
				item+"/neighbors?group_by=status&sort=due_date", in+"/work-items?sort=created&limit=100&parent="+found.Item.ID)
		})
		wg.Go(func() { p.read(ctx, "activity", item+"/activity?show=all&limit=30", nil) })
	}
}

// list reads the groups of a list, the first rows of one of them, and what the sidebar needs.
func (p *person) list(ctx context.Context, kind, in, status, filter, open string) {
	p.together(ctx, kind, open, in+"/work-item-groups?group_by=status"+filter, in+"/work-items?group_by=status&sort=due_date&limit=50&group="+status+filter)
}

func pick(p *person, texts ...string) string { return texts[p.random.IntN(len(texts))] }
