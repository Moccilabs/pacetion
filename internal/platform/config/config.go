// Package config reads the PACETION_* environment variables.
package config

import (
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	netmail "net/mail"
	"net/netip"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"

	"github.com/Moccilabs/pacetion/internal/platform/mail"
)

const minSecretLength = 32

// App configures `serve` and `worker`. It deliberately has no owner database URL:
// a running app never holds credentials that can change the schema.
type App struct {
	BaseURL     *url.URL
	SecretKey   string
	DatabaseURL string
	// CollabURL is where the collab service is. It is nil in an installation without it.
	CollabURL *url.URL
	// InternalSecret is what the app and the collab service know. It is empty when neither the
	// variable nor the file has one, and then the two do not talk to each other.
	InternalSecret string
	// InternalListenAddr is where the app answers the collab service. It must not be reachable from outside.
	InternalListenAddr string
	// Metrics turns on /metrics at InternalListenAddr, in the format of Prometheus. The cloud has it.
	Metrics bool
	// DataDir holds the local files, such as exports of workspaces.
	DataDir string
	// MaxFileBytes is the size of the largest file that people can upload.
	MaxFileBytes int64
	// S3 is nil when uploaded files are in DataDir.
	S3         *S3
	ListenAddr string
	LogLevel   slog.Level
	// SMTP is nil when the installation sends no email.
	SMTP *SMTP
	// PrivateAddresses are the ones that a web address typed in by an admin may lead to.
	PrivateAddresses []netip.Prefix
	// GitHubAPI is nil for GitHub itself. Only tests set it, to a server that acts as GitHub.
	GitHubAPI *url.URL
	// SlackAPI is the same for Slack.
	SlackAPI *url.URL
	// Demo is nil unless this installation is a public demo.
	Demo *Demo
	// Cloud is nil unless this is the cloud, where people sign up by themselves with Clerk.
	Cloud *Cloud
	// Getenv reads the variables that only the code in ee/ knows. It is nil in most tests.
	Getenv func(string) string
}

// SMTP names the mail server and the sender of all emails.
type SMTP struct {
	URL  *url.URL
	From netmail.Address
}

// Demo has the limits of a public demo.
type Demo struct {
	// PerAddress is how many demos one network address can open within an hour, and MaxActive how
	// many there can be at once.
	PerAddress, MaxActive int
	// TrustedProxies are believed when they say in X-Forwarded-For who asks.
	TrustedProxies []netip.Prefix
}

// Cloud is the application at Clerk that proves who people are.
type Cloud struct {
	// PublishableKey is for the browser. The other two are secret.
	PublishableKey, SecretKey, WebhookSecret string
	// Issuer is the address of the application at Clerk. Its tokens name it, and the browser loads the
	// sign-in form from there.
	Issuer string
	// APIURL is where this server asks Clerk about people.
	APIURL string
}

// S3 names the bucket for uploaded files.
type S3 struct {
	Endpoint             *url.URL
	Region, Bucket       string
	AccessKey, SecretKey string
}

// Migrate configures `migrate`.
type Migrate struct {
	// OwnerDatabaseURL connects as the role that owns the tables.
	OwnerDatabaseURL string
	// DatabaseURL names the limited role that `migrate` creates for the app.
	DatabaseURL string
	// SecretKey marks the backup before an upgrade, and BackupDir receives it.
	SecretKey string
	BackupDir string
	// SecretFile receives the internal secret unless the installation has one already. It is empty
	// when the variable has it.
	SecretFile string
	LogLevel   slog.Level
}

// Backup configures `backup`.
type Backup struct {
	OwnerDatabaseURL string
	SecretKey        string
	// DataDir holds the local files, BackupDir receives the backups.
	DataDir   string
	BackupDir string
	LogLevel  slog.Level
}

// Restore configures `restore`.
type Restore struct {
	OwnerDatabaseURL string
	DatabaseURL      string
	SecretKey        string
	DataDir          string
	LogLevel         slog.Level
}

// reader collects every problem, so an admin fixes the configuration in one round.
type reader struct {
	getenv   func(string) string
	missing  []string
	problems []string
}

func (r *reader) required(name string) string {
	v := strings.TrimSpace(r.getenv(name))
	if v == "" {
		r.missing = append(r.missing, name)
	}
	return v
}

func (r *reader) secret(name string) string {
	v := r.required(name)
	if v != "" && len(v) < minSecretLength {
		r.problems = append(r.problems, fmt.Sprintf("%s must have at least %d characters", name, minSecretLength))
	}
	return v
}

func (r *reader) optional(name, fallback string) string {
	if v := strings.TrimSpace(r.getenv(name)); v != "" {
		return v
	}
	return fallback
}

// internalSecret returns the secret that the app shares with the collab service: from the variable,
// or from the file that `migrate` has made.
func (r *reader) internalSecret() string {
	const name = "PACETION_INTERNAL_SECRET"
	secret, source := strings.TrimSpace(r.getenv(name)), name
	if secret == "" {
		source = r.internalSecretFile()
		content, err := os.ReadFile(source)
		if errors.Is(err, fs.ErrNotExist) {
			return ""
		}
		if err != nil {
			r.problems = append(r.problems, "the internal secret cannot be read: "+err.Error())
			return ""
		}
		secret = strings.TrimSpace(string(content))
	}
	if len(secret) < minSecretLength {
		r.problems = append(r.problems, fmt.Sprintf("%s must have at least %d characters", source, minSecretLength))
	}
	return secret
}

func (r *reader) internalSecretFile() string {
	return r.optional("PACETION_INTERNAL_SECRET_FILE", "/run/pacetion/internal-secret")
}

func (r *reader) collabURL() *url.URL {
	v := r.optional("PACETION_COLLAB_URL", "")
	if v == "" {
		return nil
	}
	u, err := url.Parse(v)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || strings.Trim(u.Path, "/") != "" || u.RawQuery != "" {
		r.problems = append(r.problems, "PACETION_COLLAB_URL must look like http://collab:8081, without a path")
		return nil
	}
	return &url.URL{Scheme: u.Scheme, Host: u.Host}
}

func (r *reader) dataDir() string   { return r.optional("PACETION_DATA_DIR", "/var/lib/pacetion") }
func (r *reader) backupDir() string { return r.optional("PACETION_BACKUP_DIR", "/backups") }

func (r *reader) logLevel() slog.Level {
	level := slog.LevelInfo
	if v := r.getenv("PACETION_LOG_LEVEL"); v != "" {
		if err := level.UnmarshalText([]byte(v)); err != nil {
			r.problems = append(r.problems, "PACETION_LOG_LEVEL must be debug, info, warn or error")
		}
	}
	return level
}

// addresses reads IP addresses and networks, separated by commas.
func (r *reader) addresses(name string) []netip.Prefix {
	var prefixes []netip.Prefix
	for _, v := range strings.FieldsFunc(r.getenv(name), func(c rune) bool { return c == ',' || c == ' ' }) {
		prefix, err := netip.ParsePrefix(v)
		if err != nil {
			var address netip.Addr
			if address, err = netip.ParseAddr(v); err == nil {
				prefix, err = address.WithZone("").Prefix(address.BitLen())
			}
		}
		if err != nil {
			r.problems = append(r.problems, name+" must list IP addresses or networks, such as 10.0.0.5, 192.168.0.0/16")
			return nil
		}
		prefixes = append(prefixes, prefix.Masked())
	}
	return prefixes
}

func (r *reader) smtp() *SMTP {
	server, from := strings.TrimSpace(r.getenv("PACETION_SMTP_URL")), strings.TrimSpace(r.getenv("PACETION_MAIL_FROM"))
	switch {
	case server == "" && from == "":
		return nil
	case server == "":
		r.problems = append(r.problems, "PACETION_MAIL_FROM needs PACETION_SMTP_URL; set both or neither")
		return nil
	case from == "":
		r.problems = append(r.problems, "PACETION_SMTP_URL needs PACETION_MAIL_FROM; set both or neither")
		return nil
	}
	// The messages never quote the URL, because it can contain a password.
	u, err := url.Parse(server)
	if err != nil || (u.Scheme != mail.SchemeSTARTTLS && u.Scheme != mail.SchemeTLS) || u.Hostname() == "" ||
		strings.Trim(u.Path, "/") != "" || u.RawQuery != "" || u.Fragment != "" {
		r.problems = append(r.problems, "PACETION_SMTP_URL must look like smtp://user:password@mail.example.com:587 or smtps://…, "+
			"with special characters in the password written as %XX")
	}
	address, err := netmail.ParseAddress(from)
	if err != nil {
		r.problems = append(r.problems, "PACETION_MAIL_FROM must be an email address, such as Pacetion <pacetion@example.com>")
		return nil
	}
	return &SMTP{URL: u, From: *address}
}

// maxFileMB is as much as S3 takes in 10,000 parts of 5 MB.
const maxFileMB = 48_000

func (r *reader) maxFileBytes() int64 {
	mb, err := strconv.ParseInt(r.optional("PACETION_MAX_FILE_MB", "50"), 10, 64)
	if err != nil || mb < 1 || mb > maxFileMB {
		r.problems = append(r.problems, fmt.Sprintf("PACETION_MAX_FILE_MB must be a whole number from 1 to %d", maxFileMB))
	}
	return mb << 20
}

// demo returns nil unless the mode is on.
func (r *reader) demo(sendsEmail bool) *Demo {
	on, err := strconv.ParseBool(r.optional("PACETION_DEMO", "false"))
	if err != nil {
		r.problems = append(r.problems, "PACETION_DEMO must be true or false")
	}
	// Checked in any case, so that a mistake does not wait for the day when the mode is turned on.
	cfg := &Demo{
		PerAddress: r.count("PACETION_DEMO_PER_ADDRESS", 10), MaxActive: r.count("PACETION_DEMO_MAX_ACTIVE", 300),
		TrustedProxies: r.addresses("PACETION_TRUSTED_PROXIES"),
	}
	if !on {
		return nil
	}
	if sendsEmail {
		r.problems = append(r.problems, "PACETION_DEMO sends no email; leave PACETION_SMTP_URL and PACETION_MAIL_FROM empty")
	}
	return cfg
}

// cloud returns nil unless the mode is on, which it is when the keys of Clerk are there.
func (r *reader) cloud(demo bool) *Cloud {
	const prefix = "PACETION_CLERK_"
	cfg := &Cloud{
		PublishableKey: r.optional(prefix+"PUBLISHABLE_KEY", ""), SecretKey: r.optional(prefix+"SECRET_KEY", ""),
		WebhookSecret: r.optional(prefix+"WEBHOOK_SECRET", ""), APIURL: r.optional(prefix+"API_URL", ""),
	}
	var missing []string
	for _, v := range []struct{ name, value string }{
		{"PUBLISHABLE_KEY", cfg.PublishableKey}, {"SECRET_KEY", cfg.SecretKey}, {"WEBHOOK_SECRET", cfg.WebhookSecret},
	} {
		if v.value == "" {
			missing = append(missing, prefix+v.name)
		}
	}
	if len(missing) == 3 && cfg.APIURL == "" {
		return nil
	}
	if len(missing) > 0 {
		r.problems = append(r.problems, "cloud mode also needs "+strings.Join(missing, ", ")+"; for an installation of your own, leave all "+prefix+" variables empty")
		return nil
	}
	if demo {
		r.problems = append(r.problems, "PACETION_DEMO and cloud mode exclude each other; leave PACETION_DEMO or all "+prefix+" variables empty")
	}
	host, live, ok := parsePublishableKey(cfg.PublishableKey)
	if !ok {
		r.problems = append(r.problems, prefix+"PUBLISHABLE_KEY must be the key of Clerk that starts with pk_live_ or pk_test_")
	}
	// The messages never quote the other two.
	switch secretLive := strings.HasPrefix(cfg.SecretKey, "sk_live_"); {
	case !secretLive && !strings.HasPrefix(cfg.SecretKey, "sk_test_"):
		r.problems = append(r.problems, prefix+"SECRET_KEY must be the key of Clerk that starts with sk_live_ or sk_test_")
	case ok && secretLive != live:
		r.problems = append(r.problems, prefix+"PUBLISHABLE_KEY and "+prefix+"SECRET_KEY must both be live or both be test keys")
	}
	if key, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(cfg.WebhookSecret, "whsec_")); err != nil || len(key) == 0 || !strings.HasPrefix(cfg.WebhookSecret, "whsec_") {
		r.problems = append(r.problems, prefix+"WEBHOOK_SECRET must be the signing secret of the webhook at Clerk, which starts with whsec_")
	}
	cfg.Issuer = "https://" + host
	if cfg.APIURL == "" {
		cfg.APIURL = "https://api.clerk.com"
	}
	u, err := url.Parse(cfg.APIURL)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || strings.Trim(u.Path, "/") != "" || u.RawQuery != "" {
		r.problems = append(r.problems, prefix+"API_URL must look like https://api.clerk.com, without a path")
	} else {
		cfg.APIURL = "https://" + u.Host
	}
	return cfg
}

// parsePublishableKey returns the host that a publishable key of Clerk names. It ends up in the
// Content-Security-Policy, so it has to be a plain host name.
func parsePublishableKey(key string) (host string, live, ok bool) {
	encoded, live := strings.CutPrefix(key, "pk_live_")
	if !live {
		if encoded, ok = strings.CutPrefix(key, "pk_test_"); !ok {
			return "", false, false
		}
	}
	decoded, err := base64.RawStdEncoding.DecodeString(strings.TrimRight(encoded, "="))
	if err != nil {
		return "", live, false
	}
	host, ok = strings.CutSuffix(string(decoded), "$")
	return host, live, ok && hostName.MatchString(host)
}

var hostName = regexp.MustCompile(`^[a-z0-9-]+(\.[a-z0-9-]+)+$`)

// testServer reads the address of a server that acts as another service.
func (r *reader) testServer(name string) *url.URL {
	v := r.optional(name, "")
	if v == "" {
		return nil
	}
	u, err := url.Parse(v)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || strings.Trim(u.Path, "/") != "" || u.RawQuery != "" {
		r.problems = append(r.problems, name+" is only for tests; leave it out")
		return nil
	}
	return &url.URL{Scheme: u.Scheme, Host: u.Host}
}

func (r *reader) metrics() bool {
	on, err := strconv.ParseBool(r.optional("PACETION_METRICS", "false"))
	if err != nil {
		r.problems = append(r.problems, "PACETION_METRICS must be true or false")
	}
	return on
}

func (r *reader) count(name string, fallback int) int {
	n, err := strconv.Atoi(r.optional(name, strconv.Itoa(fallback)))
	if err != nil || n < 1 || n > 1_000_000 {
		r.problems = append(r.problems, name+" must be a whole number from 1 to 1000000")
	}
	return n
}

func (r *reader) s3() *S3 {
	const prefix = "PACETION_S3_"
	needed := map[string]string{}
	var missing []string
	for _, name := range []string{"ENDPOINT", "BUCKET", "ACCESS_KEY", "SECRET_KEY"} {
		if needed[name] = r.optional(prefix+name, ""); needed[name] == "" {
			missing = append(missing, prefix+name)
		}
	}
	if len(missing) == len(needed) {
		return nil
	}
	if len(missing) > 0 {
		r.problems = append(r.problems, "S3 also needs "+strings.Join(missing, ", ")+"; set all of them or none")
		return nil
	}
	u, err := url.Parse(needed["ENDPOINT"])
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || strings.Trim(u.Path, "/") != "" || u.RawQuery != "" {
		r.problems = append(r.problems, "PACETION_S3_ENDPOINT must look like https://s3.eu-central-1.amazonaws.com, without the bucket")
		return nil
	}
	return &S3{
		Endpoint: &url.URL{Scheme: u.Scheme, Host: u.Host}, Region: r.optional(prefix+"REGION", "us-east-1"), Bucket: needed["BUCKET"],
		AccessKey: needed["ACCESS_KEY"], SecretKey: needed["SECRET_KEY"],
	}
}

func (r *reader) err() error {
	var parts []string
	if len(r.missing) > 0 {
		parts = append(parts, "missing required environment variables: "+strings.Join(r.missing, ", "))
	}
	parts = append(parts, r.problems...)
	if len(parts) == 0 {
		return nil
	}
	return fmt.Errorf("invalid configuration: %s", strings.Join(parts, "; "))
}

// LoadApp reads the configuration of `serve` and `worker`.
func LoadApp() (App, error) { return loadApp(os.Getenv) }

func loadApp(getenv func(string) string) (App, error) {
	r := &reader{getenv: getenv}
	base := r.required("PACETION_BASE_URL")
	cfg := App{
		SecretKey:      r.secret("PACETION_SECRET_KEY"),
		CollabURL:      r.collabURL(),
		InternalSecret: r.internalSecret(),
		DatabaseURL:    r.required("PACETION_DATABASE_URL"),
		DataDir:        r.dataDir(),
		ListenAddr:     getenv("PACETION_LISTEN_ADDR"),
		LogLevel:       r.logLevel(),
		SMTP:           r.smtp(),
		MaxFileBytes:   r.maxFileBytes(),
		S3:             r.s3(),
		Getenv:         getenv,

		InternalListenAddr: r.optional("PACETION_INTERNAL_LISTEN_ADDR", ":8090"),
		Metrics:            r.metrics(),

		PrivateAddresses: r.addresses("PACETION_ALLOWED_PRIVATE_ADDRESSES"),
		GitHubAPI:        r.testServer("PACETION_GITHUB_API_URL"),
		SlackAPI:         r.testServer("PACETION_SLACK_API_URL"),
	}
	cfg.Demo = r.demo(cfg.SMTP != nil)
	cfg.Cloud = r.cloud(cfg.Demo != nil)
	if cfg.ListenAddr == "" {
		cfg.ListenAddr = ":8080"
	}
	if base != "" {
		u, err := url.Parse(base)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || strings.Trim(u.Path, "/") != "" {
			r.problems = append(r.problems, "PACETION_BASE_URL must look like https://pacetion.example.com, without a path")
		} else {
			cfg.BaseURL = &url.URL{Scheme: u.Scheme, Host: u.Host}
		}
	}
	return cfg, r.err()
}

// LoadMigrate reads the configuration of `migrate`.
func LoadMigrate() (Migrate, error) { return loadMigrate(os.Getenv) }

func loadMigrate(getenv func(string) string) (Migrate, error) {
	r := &reader{getenv: getenv}
	cfg := Migrate{
		OwnerDatabaseURL: r.required("PACETION_OWNER_DATABASE_URL"),
		DatabaseURL:      r.required("PACETION_DATABASE_URL"),
		SecretKey:        r.secret("PACETION_SECRET_KEY"),
		BackupDir:        r.backupDir(),
		LogLevel:         r.logLevel(),
	}
	if strings.TrimSpace(getenv("PACETION_INTERNAL_SECRET")) == "" {
		cfg.SecretFile = r.internalSecretFile()
	}
	return cfg, r.err()
}

// LoadBackup reads the configuration of `backup`.
func LoadBackup() (Backup, error) { return loadBackup(os.Getenv) }

func loadBackup(getenv func(string) string) (Backup, error) {
	r := &reader{getenv: getenv}
	cfg := Backup{
		OwnerDatabaseURL: r.required("PACETION_OWNER_DATABASE_URL"),
		SecretKey:        r.secret("PACETION_SECRET_KEY"),
		DataDir:          r.dataDir(),
		BackupDir:        r.backupDir(),
		LogLevel:         r.logLevel(),
	}
	return cfg, r.err()
}

// LoadRestore reads the configuration of `restore`.
func LoadRestore() (Restore, error) { return loadRestore(os.Getenv) }

func loadRestore(getenv func(string) string) (Restore, error) {
	r := &reader{getenv: getenv}
	cfg := Restore{
		OwnerDatabaseURL: r.required("PACETION_OWNER_DATABASE_URL"),
		DatabaseURL:      r.required("PACETION_DATABASE_URL"),
		SecretKey:        r.secret("PACETION_SECRET_KEY"),
		DataDir:          r.dataDir(),
		LogLevel:         r.logLevel(),
	}
	return cfg, r.err()
}
