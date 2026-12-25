// Package config reads the PACETION_* environment variables.
package config

import (
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"strings"
)

const minSecretLength = 32

// App configures `serve` and `worker`. It deliberately has no owner database URL:
// a running app never holds credentials that can change the schema.
type App struct {
	BaseURL        *url.URL
	SecretKey      string
	InternalSecret string
	DatabaseURL    string
	ListenAddr     string
	LogLevel       slog.Level
}

// Migrate configures `migrate`.
type Migrate struct {
	// OwnerDatabaseURL connects as the role that owns the tables.
	OwnerDatabaseURL string
	// DatabaseURL names the limited role that `migrate` creates for the app.
	DatabaseURL string
	LogLevel    slog.Level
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

func (r *reader) logLevel() slog.Level {
	level := slog.LevelInfo
	if v := r.getenv("PACETION_LOG_LEVEL"); v != "" {
		if err := level.UnmarshalText([]byte(v)); err != nil {
			r.problems = append(r.problems, "PACETION_LOG_LEVEL must be debug, info, warn or error")
		}
	}
	return level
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
		InternalSecret: r.secret("PACETION_INTERNAL_SECRET"),
		DatabaseURL:    r.required("PACETION_DATABASE_URL"),
		ListenAddr:     getenv("PACETION_LISTEN_ADDR"),
		LogLevel:       r.logLevel(),
	}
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
		LogLevel:         r.logLevel(),
	}
	return cfg, r.err()
}
