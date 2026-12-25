package config

import (
	"strings"
	"testing"
)

func env(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func validApp() map[string]string {
	return map[string]string{
		"PACETION_BASE_URL":        "https://pacetion.example.com",
		"PACETION_SECRET_KEY":      strings.Repeat("s", 32),
		"PACETION_INTERNAL_SECRET": strings.Repeat("i", 32),
		"PACETION_DATABASE_URL":    "postgres://app@db/pacetion",
	}
}

func TestLoadAppNamesEveryMissingVariable(t *testing.T) {
	_, err := loadApp(env(nil))
	if err == nil {
		t.Fatal("expected an error")
	}
	for name := range validApp() {
		if !strings.Contains(err.Error(), name) {
			t.Errorf("error does not name %s: %v", name, err)
		}
	}
}

func TestLoadAppRejectsBadValues(t *testing.T) {
	for name, tc := range map[string]struct{ key, value string }{
		"short secret":  {"PACETION_SECRET_KEY", "short"},
		"no scheme":     {"PACETION_BASE_URL", "pacetion.example.com"},
		"with path":     {"PACETION_BASE_URL", "https://example.com/pacetion"},
		"bad log level": {"PACETION_LOG_LEVEL", "loud"},
	} {
		t.Run(name, func(t *testing.T) {
			m := validApp()
			m[tc.key] = tc.value
			if _, err := loadApp(env(m)); err == nil || !strings.Contains(err.Error(), tc.key) {
				t.Fatalf("want an error naming %s, got %v", tc.key, err)
			}
		})
	}
}

func TestLoadAppAcceptsValidConfiguration(t *testing.T) {
	m := validApp()
	m["PACETION_BASE_URL"] += "/"
	cfg, err := loadApp(env(m))
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.BaseURL.String(); got != "https://pacetion.example.com" {
		t.Errorf("base URL = %q", got)
	}
	if cfg.ListenAddr != ":8080" {
		t.Errorf("listen address = %q", cfg.ListenAddr)
	}
}

func TestLoadMigrateNamesEveryMissingVariable(t *testing.T) {
	_, err := loadMigrate(env(nil))
	for _, name := range []string{"PACETION_OWNER_DATABASE_URL", "PACETION_DATABASE_URL"} {
		if err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("error does not name %s: %v", name, err)
		}
	}
}

func TestBackupAndRestoreNameEveryMissingVariable(t *testing.T) {
	_, backupErr := loadBackup(env(nil))
	_, restoreErr := loadRestore(env(nil))
	for name, err := range map[string]error{
		"PACETION_OWNER_DATABASE_URL": backupErr, "PACETION_SECRET_KEY": backupErr, "PACETION_DATABASE_URL": restoreErr,
	} {
		if err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("error does not name %s: %v", name, err)
		}
	}
	if restoreErr == nil || !strings.Contains(restoreErr.Error(), "PACETION_SECRET_KEY") {
		t.Errorf("restore does not ask for the secret key: %v", restoreErr)
	}
}

func TestBackupFoldersHaveDefaults(t *testing.T) {
	m := map[string]string{"PACETION_OWNER_DATABASE_URL": "postgres://owner@db/pacetion", "PACETION_SECRET_KEY": strings.Repeat("s", 32)}
	cfg, err := loadBackup(env(m))
	if err != nil || cfg.DataDir != "/var/lib/pacetion" || cfg.BackupDir != "/backups" {
		t.Errorf("got %+v, %v", cfg, err)
	}
	m["PACETION_BACKUP_DIR"] = "/mnt/disk"
	if cfg, _ := loadBackup(env(m)); cfg.BackupDir != "/mnt/disk" {
		t.Errorf("backup folder = %q", cfg.BackupDir)
	}
}
