package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"runtime"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"

	"github.com/Moccilabs/pacetion/internal/content"
	"github.com/Moccilabs/pacetion/internal/demo"
	"github.com/Moccilabs/pacetion/internal/document"
	"github.com/Moccilabs/pacetion/internal/entitlement"
	"github.com/Moccilabs/pacetion/internal/identity"
	"github.com/Moccilabs/pacetion/internal/identity/clerk"
	"github.com/Moccilabs/pacetion/internal/integration"
	"github.com/Moccilabs/pacetion/internal/integration/connection"
	"github.com/Moccilabs/pacetion/internal/integration/github"
	"github.com/Moccilabs/pacetion/internal/integration/slack"
	"github.com/Moccilabs/pacetion/internal/notify"
	"github.com/Moccilabs/pacetion/internal/planning"
	"github.com/Moccilabs/pacetion/internal/platform/authz"
	"github.com/Moccilabs/pacetion/internal/platform/config"
	"github.com/Moccilabs/pacetion/internal/platform/db"
	"github.com/Moccilabs/pacetion/internal/platform/event"
	"github.com/Moccilabs/pacetion/internal/platform/export"
	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
	"github.com/Moccilabs/pacetion/internal/platform/live"
	"github.com/Moccilabs/pacetion/internal/platform/mail"
	"github.com/Moccilabs/pacetion/internal/platform/metrics"
	"github.com/Moccilabs/pacetion/internal/platform/quota"
	"github.com/Moccilabs/pacetion/internal/platform/secret"
	"github.com/Moccilabs/pacetion/internal/platform/signedid"
	"github.com/Moccilabs/pacetion/internal/platform/storage"
	"github.com/Moccilabs/pacetion/internal/platform/tenancy"
	"github.com/Moccilabs/pacetion/internal/platform/version"
	"github.com/Moccilabs/pacetion/internal/platform/webhook"
	"github.com/Moccilabs/pacetion/internal/project"
	"github.com/Moccilabs/pacetion/internal/readmodel"
	"github.com/Moccilabs/pacetion/internal/workitem"
	"github.com/Moccilabs/pacetion/internal/workspace"
	"github.com/Moccilabs/pacetion/web"
)

const (
	// shutdownTimeout is how long requests and jobs may finish, and cancelTimeout how long jobs
	// that were cancelled after that may clean up. Together they are shorter than
	// stop_grace_period in compose.yaml.
	shutdownTimeout = 15 * time.Second
	cancelTimeout   = 10 * time.Second
	jobTimeout      = time.Minute
	storageTimeout  = 30 * time.Second // of the check at the start
	// rescueAfter is when a job runs again whose process was killed, unless it has more time than
	// jobTimeout.
	rescueAfter = 2 * time.Minute
)

// consumers receive every event. Later modules add theirs here. sendsEmail is whether there is SMTP.
func consumers(sendsEmail bool, connections *connection.Connections) []event.Consumer {
	return []event.Consumer{
		notify.Consumer(workspace.Directory{}, project.Directory{}, workitem.Directory{}, sendsEmail, slackConnections{connections}),
		slack.Consumer(connections),
	}
}

// app wires the modules together.
type app struct {
	cfg        config.App
	log        *slog.Logger
	pool       *pgxpool.Pool
	db         *tenancy.DB
	jobs       *river.Client[pgx.Tx]
	live       *live.Hub
	paid       paidParts        // nil without the code in ee/
	demo       *demo.Service    // nil unless this is a public demo
	cloud      *clerk.Service   // nil unless this is the cloud
	metrics    *metrics.Metrics // nil unless they are on
	withWorker bool
	softStop   time.Duration // shutdownTimeout, and less in tests

	identity   *identity.Service
	workspaces *workspace.Service
	projects   *project.Service
	workItems  *workitem.Service
	planning   *planning.Service
	documents  *document.Service
	pages      *content.Service
	imports    *integration.Service
	connected  *connection.Connections
	github     *github.Service
	slack      *slack.Service
	inbox      *notify.Service
	readmodel  *readmodel.Service
	files      *storage.Store
}

// featureEmail is listed by GET /instance when this installation can send email.
const featureEmail = "email"

func newApp(ctx context.Context, cfg config.App, log *slog.Logger, withWorker bool) (_ *app, err error) {
	a := &app{cfg: cfg, log: log, withWorker: withWorker, softStop: shutdownTimeout}
	if a.pool, err = db.Open(ctx, cfg.DatabaseURL); err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			a.pool.Close()
		}
	}()
	a.db = tenancy.New(a.pool)
	signer, err := signedid.NewSigner(cfg.SecretKey)
	if err != nil {
		return nil, fmt.Errorf("derive the key for links: %w", err)
	}
	// Only the cloud has limits. Whoever adds something asks for them.
	limits, entitlements := quota.New(), entitlement.New(nil)
	if newPaidParts != nil {
		if a.paid, err = newPaidParts(paidDeps{cfg, a.db, log, func() *river.Client[pgx.Tx] { return a.jobs }, withWorker, limits}); err != nil {
			return nil, err
		}
		entitlements = a.paid.Entitlements()
	}
	if cfg.Cloud != nil {
		limits.From(entitlements)
	}
	if a.files, err = a.newStore(limits); err != nil {
		return nil, err
	}
	if cfg.Cloud != nil {
		a.cloud = clerk.New(clerk.Options{DB: a.db, Config: *cfg.Cloud, BaseURL: cfg.BaseURL, Jobs: func() *river.Client[pgx.Tx] { return a.jobs }, Log: log})
	}
	box, err := secret.NewBox(cfg.SecretKey)
	if err != nil {
		return nil, fmt.Errorf("derive the key for stored secrets: %w", err)
	}
	a.connected = connection.New(box, func(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID) error {
		return entitlements.RequireInPlan(ctx, tx, workspaceID, entitlement.Integrations)
	})
	links, resetLinks, inboxLinks := workspace.NewLinks(signer, cfg.BaseURL), identity.NewLinks(signer, cfg.BaseURL), notify.NewLinks(signer, cfg.BaseURL)
	if a.jobs, err = a.newJobClient(links, resetLinks, inboxLinks); err != nil {
		return nil, fmt.Errorf("prepare background jobs: %w", err)
	}
	itemUpkeep := workitem.NewUpkeep(a.jobs, identity.Directory{}, project.Directory{}, document.Texts{})
	a.projects = project.New(a.db, a.jobs, workspace.Directory{}, identity.Directory{}, itemUpkeep, planning.NewUpkeep(a.jobs), integration.Directory{}, content.NewUpkeep(a.jobs, document.Texts{}), limits)
	a.workItems = workitem.New(a.db, a.jobs, workspace.Directory{}, identity.Directory{}, project.Directory{}, planning.Directory{}, document.Texts{}, a.files)
	a.planning = planning.New(a.db, a.jobs, workspace.Directory{}, identity.Directory{}, project.Directory{}, itemUpkeep, readmodel.Directory{})
	a.inbox = notify.New(a.db, notify.Parts{
		Members: workspace.Directory{}, Users: identity.Directory{}, Projects: project.Directory{}, Items: a.workItems, Involved: workitem.Directory{},
		Links: inboxLinks, Slack: slackConnections{a.connected}, SendsEmail: cfg.SMTP != nil,
	})
	a.pages = content.New(a.db, a.jobs, workspace.Directory{}, identity.Directory{}, project.Directory{}, document.Texts{}, a.files)
	if a.documents, err = document.New(a.db, a.jobs, document.Parts{
		Users: identity.Directory{}, Owners: map[string]document.Owner{"work_item": a.workItems, content.Subject: a.pages},
		Access: a.access, Collab: cfg.CollabURL, Secret: cfg.InternalSecret, Log: log,
	}); err != nil {
		return nil, err
	}
	a.workspaces = workspace.New(a.db, a.jobs, identity.Directory{}, a.projects, links, cfg.SMTP != nil, a.files, limits)
	if a.identity, err = identity.New(a.db, a.jobs, a.workspaces, a.passwordRule(), resetLinks, cfg.SMTP != nil, a.files); err != nil {
		return nil, err
	}
	a.readmodel = readmodel.New(a.db, a.files)
	a.imports = integration.New(a.db, a.jobs, integration.Modules{
		Workspaces: workspace.Directory{}, Users: identity.Directory{}, Projects: project.Directory{}, Cycles: planning.Directory{},
		Labels: a.projects, People: a.readmodel, Items: importedItems{a.workItems},
		ProjectItems: a.readmodel, Files: a.files.Disk, Data: exportedData(a.files),
	})
	a.github, a.slack = a.newGitHub(signer, a.connected), a.newSlack(a.connected)
	if cfg.Demo != nil {
		if a.demo, err = a.newDemo(ctx); err != nil {
			return nil, err
		}
	}
	if a.cloud != nil {
		if err := a.checkCloud(ctx); err != nil {
			return nil, err
		}
	}
	if cfg.Metrics {
		a.metrics = metrics.New(a.pool, a.documents.CollabCheck(), log)
	}
	a.live = live.New(a.pool.Config().ConnConfig, a.db, log)
	a.live.OnAccess(a.documents.Recheck)
	if a.paid != nil {
		a.live.On(event.LicenseChanged, a.paid.Forget)
	}
	return a, nil
}

// inTexts is the storage.Owner of what work items and pages have. Images are copied from the text of one to
// that of another, so each of them may need a file that came with the other.
func inTexts(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID, ids []uuid.UUID) ([]uuid.UUID, error) {
	items, err := workitem.NeededFiles(ctx, tx, workspaceID, ids)
	if err != nil {
		return nil, err
	}
	pages, err := content.NeededFiles(ctx, tx, workspaceID, ids)
	return append(items, pages...), err
}

// newStore returns the files that people upload. Every module that owns things with files is here.
func (a *app) newStore(limits *quota.Limits) (*storage.Store, error) {
	cfg := storage.Config{
		DB: a.db, Disk: storage.NewDisk(a.cfg.DataDir), MaxBytes: a.cfg.MaxFileBytes, Jobs: func() *river.Client[pgx.Tx] { return a.jobs },
		Workspaces: workspace.Directory{}.IDs,
		Owners: map[string]storage.Owner{
			storage.Person: identity.NeededFiles, workspace.FileOwner: workspace.NeededFiles, workitem.FileOwner: inTexts, content.Subject: inTexts,
		},
		Limits: limits,
	}
	if s3 := a.cfg.S3; s3 != nil {
		bucket := storage.S3Config(*s3)
		cfg.S3 = &bucket
	}
	return storage.New(cfg)
}

// exportedData lists what an export of a workspace has. Every module that owns tables is here.
func exportedData(files *storage.Store) *export.Registry {
	r := export.NewRegistry()
	for _, register := range []func(*export.Registry){
		workspace.RegisterExport, project.RegisterExport, planning.RegisterExport, workitem.RegisterExport, document.RegisterExport, content.RegisterExport,
		event.RegisterExport, integration.RegisterExport, readmodel.RegisterExport, files.RegisterExport, notify.RegisterExport,
		connection.RegisterExport, github.RegisterExport, slack.RegisterExport,
	} {
		register(r)
	}
	exportPaidData(r)
	return r
}

// importedItems lets imports create work items.
type importedItems struct{ service *workitem.Service }

func (i importedItems) Import(ctx context.Context, tx pgx.Tx, actor authz.Actor, projectID, importID uuid.UUID, items []integration.Item) error {
	created := make([]workitem.NewItem, len(items))
	for n, item := range items {
		created[n] = workitem.NewItem{
			Title: item.Title, Description: item.Description, StatusID: item.StatusID, Priority: item.Priority, AssigneeID: item.AssigneeID,
			AssigneeText: item.AssigneeText, LabelIDs: item.LabelIDs, DueDate: item.DueDate, Estimate: item.Estimate, CycleID: item.CycleID,
		}
	}
	return i.service.Import(ctx, tx, actor, projectID, importID, created)
}

// passwordRule knows the provider that can be used instead of a password. That is Clerk in the cloud,
// and only ee/ has another one.
func (a *app) passwordRule() *identity.PasswordRule {
	if a.cloud != nil {
		return identity.NewPasswordRule(workspace.Directory{}, a.cloud)
	}
	if a.paid == nil {
		return identity.NewPasswordRule(workspace.Directory{}, nil)
	}
	return identity.NewPasswordRule(workspace.Directory{}, a.paid.SignIn())
}

func (a *app) close() {
	a.live.Close()
	a.pool.Close()
}

// newJobClient returns a client that can queue jobs, and run them if this process works.
func (a *app) newJobClient(links *workspace.Links, resetLinks *identity.Links, inboxLinks *notify.Links) (*river.Client[pgx.Tx], error) {
	cfg := &river.Config{
		// River logs every maintenance pass; only problems matter here.
		Logger:     slog.New(minLevel{a.log.Handler(), slog.LevelWarn}),
		Workers:    river.NewWorkers(),
		JobTimeout: jobTimeout, RescueStuckJobsAfter: rescueAfter,
		// Rebuilding indexes needs the table owner, which the app is not.
		ReindexerSchedule: river.NeverSchedule(),
	}
	// These stay nil without SMTP. A nil *mail.Sender in an interface would not be nil.
	var inviteMailer workspace.Mailer
	var resetMailer identity.Mailer
	var inboxMailer notify.Mailer
	var paidMailer emailSender
	if a.cfg.SMTP != nil {
		sender := mail.NewSender(a.cfg.SMTP.URL, a.cfg.SMTP.From)
		inviteMailer, resetMailer, inboxMailer, paidMailer = sender, sender, sender, sender
	}
	if err := errors.Join(
		event.AddWorkers(cfg.Workers, a.db, consumers(a.cfg.SMTP != nil, a.connected)),
		identity.AddJobs(cfg, a.db, a.passwordRule(), resetLinks, resetMailer),
		workspace.AddJobs(cfg, a.db, identity.Directory{}, links, inviteMailer, a.files),
		a.files.AddJobs(cfg),
		project.AddJobs(cfg, func() *project.Service { return a.projects }),
		integration.AddJobs(cfg, func() *integration.Service { return a.imports }),
		webhook.AddJobs(cfg, a.db),
		github.AddJobs(cfg, func() *github.Service { return a.github }),
		slack.AddJobs(cfg, func() *slack.Service { return a.slack }),
		notify.AddJobs(cfg, notifyJobs(a.db, inboxLinks, inboxMailer, slackMessages{slackConnections{a.connected}, func() *slack.Service { return a.slack }})),
	); err != nil {
		return nil, err
	}
	if a.paid != nil {
		if err := a.paid.AddJobs(cfg, a.cfg.BaseURL, paidMailer); err != nil {
			return nil, err
		}
	}
	if a.cfg.Demo != nil {
		if err := demo.AddJobs(cfg, func() *demo.Service { return a.demo }); err != nil {
			return nil, err
		}
	}
	if a.cloud != nil {
		if err := a.cloud.AddJobs(cfg, func() *identity.Service { return a.identity }); err != nil {
			return nil, err
		}
	}
	if a.withWorker {
		cfg.Queues = map[string]river.QueueConfig{river.QueueDefault: {MaxWorkers: 4 * runtime.NumCPU()}, integration.Queue: {MaxWorkers: 2}, integration.ExportQueue: {MaxWorkers: 1}, storage.Queue: {MaxWorkers: 1}, notify.SlackQueue: {MaxWorkers: 8}, slack.Queue: {MaxWorkers: 4}}
		if a.cfg.Demo != nil {
			cfg.Queues[demo.Queue] = river.QueueConfig{MaxWorkers: 1}
		}
		if a.cloud != nil {
			cfg.Queues[clerk.Queue] = river.QueueConfig{MaxWorkers: clerk.QueueWorkers}
		}
		if a.paid != nil {
			maps.Copy(cfg.Queues, a.paid.Queues())
		}
	} else {
		cfg.PeriodicJobs = nil
	}
	return river.NewClient(riverpgxv5.New(a.pool), cfg)
}

// register adds the operations of all modules.
func (a *app) register(api huma.API) {
	var cookie httpapi.SessionCookie
	if a.cfg.BaseURL != nil {
		cookie = httpapi.NewSessionCookie(a.cfg.BaseURL)
	}
	if a.demo != nil {
		api = demo.Restrict(api)
	}
	if a.cloud != nil {
		api = httpapi.Restrict(api, clerk.Operations, httpapi.NotFound())
	}
	authed := httpapi.RequireUser(api, cookie, a.identity.Authenticate)
	a.registerInstance(api)
	// Without the mode, these addresses do not exist. The description of the API has them anyway: it
	// is made without a database, and says when they are there.
	if a.demo != nil || a.db == nil {
		a.demo.Register(api, authed, cookie, a.identity.Authenticate)
	}
	if a.cloud != nil || a.db == nil {
		a.cloud.Register(api, cookie, a.identity)
	}
	a.identity.Register(api, authed, cookie)
	a.workspaces.Register(api, authed)
	members := a.workspaces.MemberGroup(authed)
	a.projects.Register(members)
	a.workItems.Register(members)
	a.planning.Register(members)
	a.documents.Register(members)
	a.pages.Register(members)
	a.imports.Register(members)
	connection.Register(members, a.db, a.connected)
	a.github.Register(api, members)
	a.slack.Register(members)
	a.inbox.Register(api, members)
	a.readmodel.Register(members)
	a.live.Register(members, a.access)
	if a.paid != nil {
		a.paid.Register(paidRoutes{public: api, authed: authed, members: members, cookie: cookie, accounts: a.identity})
	}
}

// access is what someone may still see while they stay connected.
func (a *app) access(ctx context.Context, user httpapi.User, workspaceID uuid.UUID) (authz.Actor, bool, error) {
	if ok, err := a.identity.IsSignedIn(ctx, user.SessionID); err != nil || !ok {
		return authz.Actor{}, false, err
	}
	return a.workspaces.Actor(ctx, user.ID, workspaceID)
}

type instanceOutput struct {
	Body instanceBody
}

type instanceBody struct {
	Version       string   `json:"version" example:"0.1.0"`
	Edition       string   `json:"edition" enum:"core,enterprise"`
	Features      []string `json:"features" nullable:"false" doc:"Optional features that are on. Clients ignore names they do not know."`
	SetupRequired bool     `json:"setup_required" doc:"Whether the first account still has to be created."`
	MaxFileBytes  int64    `json:"max_file_bytes" example:"52428800" doc:"The size of the largest file that people can attach."`
	// Clerk is how the web app recognizes the cloud.
	Clerk *clerkBody `json:"clerk,omitempty" doc:"Only in the cloud, where people sign up and sign in with Clerk."`
}

type clerkBody struct {
	PublishableKey string `json:"publishable_key" doc:"Names the application at Clerk. It is not a secret."`
}

func (a *app) registerInstance(api huma.API) {
	huma.Register(api, huma.Operation{
		OperationID: "get-instance", Method: http.MethodGet, Path: "/instance", Tags: []string{"Installation"},
		Summary: "Get the server version and features",
	}, func(ctx context.Context, _ *struct{}) (*instanceOutput, error) {
		setupRequired, err := a.identity.SetupRequired(ctx)
		if err != nil {
			return nil, err
		}
		features := []string{}
		if a.demo != nil {
			setupRequired = false // nobody ever sets up a demo
			features = append(features, featureDemo)
		}
		if a.cfg.SMTP != nil {
			features = append(features, featureEmail)
		}
		signIn, err := a.identity.Features(ctx)
		if err != nil {
			return nil, err
		}
		features = append(features, signIn...)
		if a.paid != nil {
			paid, err := a.paid.Features(ctx)
			if err != nil {
				return nil, err
			}
			features = append(features, paid...)
		}
		out := &instanceOutput{Body: instanceBody{
			Version: version.Version, Edition: edition, Features: features, SetupRequired: setupRequired, MaxFileBytes: a.cfg.MaxFileBytes,
		}}
		if a.cloud != nil {
			out.Body.SetupRequired = false // whoever comes first is nobody special
			out.Body.Clerk = &clerkBody{PublishableKey: a.cfg.Cloud.PublishableKey}
		}
		return out, nil
	})
}

func (a *app) handler() http.Handler {
	policy := "" // no other server
	if a.cloud != nil {
		policy = clerk.ContentPolicy(*a.cfg.Cloud)
	}
	var observe httpapi.Observer
	if a.metrics != nil {
		observe = a.metrics.Observe
	}
	return httpapi.NewHandler(httpapi.Options{
		BaseURL: a.cfg.BaseURL, Log: a.log, Healthy: a.db.Ping,
		Web: a.inbox.OneClick(httpapi.WebApp(web.Files())), CrossOrigin: paidCrossOrigin, Policy: policy, Register: a.register, Observe: observe,
		Raw: map[string]http.Handler{
			document.ConnectPath: httpapi.RequireSession(httpapi.NewSessionCookie(a.cfg.BaseURL), a.identity.Authenticate, a.documents.Connect(a.cfg.BaseURL)),
		},
	})
}

// serve answers HTTP requests until ctx ends, then lets running requests and jobs finish.
func (a *app) serve(ctx context.Context) error {
	var token string
	if a.demo == nil && a.cloud == nil {
		var err error
		if token, err = a.identity.IssueSetupToken(ctx); err != nil {
			return err
		}
	}
	if a.cfg.BaseURL.Scheme != "https" {
		a.log.WarnContext(ctx, "PACETION_BASE_URL is not https: passwords and sessions travel unencrypted unless this is a local test")
	}

	server := &http.Server{
		Addr: a.cfg.ListenAddr, Handler: a.handler(),
		ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 30 * time.Second, IdleTimeout: 2 * time.Minute,
		ErrorLog: slog.NewLogLogger(a.log.Handler(), slog.LevelWarn),
	}
	failed := make(chan error, 2)
	internal := a.serveInternal(failed)
	if a.withWorker {
		if err := a.jobs.Start(context.WithoutCancel(ctx)); err != nil {
			return fmt.Errorf("start background jobs: %w", err)
		}
	}
	a.documents.Start(ctx)
	a.live.Start()
	go a.checkStorage(ctx)
	go func() { failed <- server.ListenAndServe() }()
	a.log.InfoContext(ctx, "serving", "address", a.cfg.ListenAddr, "url", a.cfg.BaseURL.String(),
		"version", version.Version, "edition", edition, "worker", a.withWorker)
	if token != "" {
		a.log.InfoContext(ctx, "no account exists yet: open the setup page and paste this token",
			"setup_token", token, "setup_url", a.cfg.BaseURL.JoinPath("setup").String())
	}

	var err error
	select {
	case err = <-failed:
		err = fmt.Errorf("serve http: %w", err)
	case <-ctx.Done():
		a.log.Info("shutting down")
	}
	stopCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), a.softStop)
	defer cancel()
	a.live.Close() // open pages would keep the server waiting
	// The collab service may still store something until the end.
	return errors.Join(err, server.Shutdown(stopCtx), a.stopJobs(stopCtx), internal.Shutdown(stopCtx))
}

// internalHandler answers the collab service and whoever collects the metrics. It is nil when there is
// neither.
func (a *app) internalHandler() http.Handler {
	collab := a.documents.Internal()
	if a.metrics == nil {
		return collab
	}
	mux := http.NewServeMux()
	mux.Handle("GET "+metrics.Path, a.metrics.Handler())
	if collab != nil {
		mux.Handle("/", collab)
	}
	return mux
}

// serveInternal answers on a port of its own (AD-8), which stays closed when nobody needs it.
func (a *app) serveInternal(failed chan<- error) *http.Server {
	server := &http.Server{
		Addr: a.cfg.InternalListenAddr, Handler: a.internalHandler(), ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute,
		ErrorLog: slog.NewLogLogger(a.log.Handler(), slog.LevelWarn),
	}
	if a.documents.CollabCheck() == nil {
		a.log.Warn("pages can only be read: there is no collab service. The current compose.yaml has it")
	}
	if server.Handler == nil {
		return server
	}
	go func() {
		if err := server.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
			failed <- fmt.Errorf("serve the internal api: %w", err)
		}
	}()
	return server
}

// checkStorage tells whoever runs the server when files cannot be stored. Everything else works
// without them, so it is no reason to stop.
func (a *app) checkStorage(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, storageTimeout)
	defer cancel()
	if err := a.files.Check(ctx); err != nil {
		a.log.ErrorContext(ctx, "the bucket for files cannot be used: check the PACETION_S3_ variables", "error", err)
	}
}

// work runs background jobs until ctx ends.
func (a *app) work(ctx context.Context) error {
	if err := a.jobs.Start(context.WithoutCancel(ctx)); err != nil {
		return fmt.Errorf("start background jobs: %w", err)
	}
	a.log.InfoContext(ctx, "worker started", "version", version.Version, "edition", edition)
	<-ctx.Done()
	a.log.Info("shutting down")
	stopCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), a.softStop)
	defer cancel()
	return a.stopJobs(stopCtx)
}

// stopJobs lets jobs finish until ctx ends, and then cancels the rest. A job that went on
// would keep its connection, and the pool cannot close before it has all of them back.
func (a *app) stopJobs(ctx context.Context) error {
	if !a.withWorker || a.jobs.Stop(ctx) == nil {
		return nil
	}
	a.log.Info("cancelling jobs that still run")
	cancelCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cancelTimeout)
	defer cancel()
	return a.jobs.StopAndCancel(cancelCtx)
}

// minLevel raises the lowest level that a handler writes.
type minLevel struct {
	slog.Handler
	level slog.Level
}

func (h minLevel) Enabled(ctx context.Context, level slog.Level) bool {
	return level >= h.level && h.Handler.Enabled(ctx, level)
}

func (h minLevel) WithAttrs(attrs []slog.Attr) slog.Handler {
	return minLevel{h.Handler.WithAttrs(attrs), h.level}
}

func (h minLevel) WithGroup(name string) slog.Handler {
	return minLevel{h.Handler.WithGroup(name), h.level}
}
