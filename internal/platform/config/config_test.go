package config

import (
	"encoding/base64"
	"fmt"
	"maps"
	"os"
	"path/filepath"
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
		if name == "PACETION_INTERNAL_SECRET" {
			continue // migrate makes one
		}
		if !strings.Contains(err.Error(), name) {
			t.Errorf("error does not name %s: %v", name, err)
		}
	}
}

func TestLoadAppRejectsBadValues(t *testing.T) {
	for name, tc := range map[string]struct{ key, value string }{
		"short secret":  {"PACETION_SECRET_KEY", "short"},
		"short, shared": {"PACETION_INTERNAL_SECRET", "short"},
		"collab":        {"PACETION_COLLAB_URL", "collab:8081"},
		"collab path":   {"PACETION_COLLAB_URL", "http://collab:8081/ws"},
		"no scheme":     {"PACETION_BASE_URL", "pacetion.example.com"},
		"with path":     {"PACETION_BASE_URL", "https://example.com/pacetion"},
		"bad log level": {"PACETION_LOG_LEVEL", "loud"},
		"SMTP alone":    {"PACETION_SMTP_URL", "smtp://mail.example.com"},
		"sender alone":  {"PACETION_MAIL_FROM", "pacetion@example.com"},
		"host name":     {"PACETION_ALLOWED_PRIVATE_ADDRESSES", "10.0.0.5, idp.internal"},
		"bad network":   {"PACETION_ALLOWED_PRIVATE_ADDRESSES", "10.0.0.0/33"},
		"unclear demo":  {"PACETION_DEMO", "maybe"},
		"no demos":      {"PACETION_DEMO_MAX_ACTIVE", "0"},
		"no openings":   {"PACETION_DEMO_PER_ADDRESS", "many"},
		"bad GitHub":    {"PACETION_GITHUB_API_URL", "ftp://x"},
		"bad Slack":     {"PACETION_SLACK_API_URL", "https://slack.example/api"},
		"bad proxy":     {"PACETION_TRUSTED_PROXIES", "proxy"},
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
	if cfg.Getenv("PACETION_BASE_URL") != m["PACETION_BASE_URL"] {
		t.Error("the code in ee/ cannot read its variables")
	}
	if cfg.ListenAddr != ":8080" {
		t.Errorf("listen address = %q", cfg.ListenAddr)
	}
	if cfg.DataDir != "/var/lib/pacetion" {
		t.Errorf("data folder = %q", cfg.DataDir)
	}
}

// E17-REQ-13: an installation of somebody's own opens no further port for them.
func TestLoadMetrics(t *testing.T) {
	m := validApp()
	for value, want := range map[string]bool{"": false, "false": false, "true": true} {
		m["PACETION_METRICS"] = value
		if cfg, err := loadApp(env(m)); err != nil || cfg.Metrics != want {
			t.Errorf("%q gives %v, %v", value, cfg.Metrics, err)
		}
	}
	m["PACETION_METRICS"] = "9100"
	if _, err := loadApp(env(m)); err == nil || !strings.Contains(err.Error(), "PACETION_METRICS") {
		t.Errorf("got %v", err)
	}
}

// E18-REQ-01, E18-REQ-07
func TestLoadDemo(t *testing.T) {
	m := validApp()
	if cfg, err := loadApp(env(m)); err != nil || cfg.Demo != nil {
		t.Fatalf("demo mode is on without a setting: %+v, %v", cfg.Demo, err)
	}
	m["PACETION_DEMO"] = "true"
	cfg, err := loadApp(env(m))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Demo == nil || cfg.Demo.PerAddress != 10 || cfg.Demo.MaxActive != 300 || cfg.Demo.TrustedProxies != nil {
		t.Errorf("limits = %+v", cfg.Demo)
	}
	m["PACETION_DEMO_PER_ADDRESS"], m["PACETION_DEMO_MAX_ACTIVE"], m["PACETION_TRUSTED_PROXIES"] = "3", "20", "10.0.0.5, 172.16.0.0/12"
	if cfg, err = loadApp(env(m)); err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprint(cfg.Demo.PerAddress, cfg.Demo.MaxActive, cfg.Demo.TrustedProxies); got != "3 20 [10.0.0.5/32 172.16.0.0/12]" {
		t.Errorf("limits = %s", got)
	}
	m["PACETION_SMTP_URL"], m["PACETION_MAIL_FROM"] = "smtp://mail.example.com", "pacetion@example.com"
	if _, err := loadApp(env(m)); err == nil || !strings.Contains(err.Error(), "PACETION_SMTP_URL") {
		t.Errorf("a demo may send email: %v", err)
	}
}

func TestLoadMigrateNamesEveryMissingVariable(t *testing.T) {
	_, err := loadMigrate(env(nil))
	for _, name := range []string{"PACETION_OWNER_DATABASE_URL", "PACETION_DATABASE_URL", "PACETION_SECRET_KEY"} {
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
	m["PACETION_DATABASE_URL"] = "postgres://app@db/pacetion"
	if cfg, err := loadMigrate(env(m)); err != nil || cfg.BackupDir != "/mnt/disk" {
		t.Errorf("migrate got %+v, %v", cfg, err)
	}
}

func TestLoadAppReadsSMTP(t *testing.T) {
	m := validApp()
	cfg, err := loadApp(env(m))
	if err != nil || cfg.SMTP != nil {
		t.Fatalf("without SMTP variables: %+v, %v", cfg.SMTP, err)
	}

	m["PACETION_SMTP_URL"], m["PACETION_MAIL_FROM"] = "smtps://user:p%40ss@mail.example.com:465", "Pacetion <pacetion@example.com>"
	if cfg, err = loadApp(env(m)); err != nil {
		t.Fatal(err)
	}
	if password, _ := cfg.SMTP.URL.User.Password(); password != "p@ss" || cfg.SMTP.From.Address != "pacetion@example.com" {
		t.Errorf("SMTP = %+v", cfg.SMTP)
	}

	for name, tc := range map[string]struct{ url, from, names string }{
		"scheme":   {"https://user:hunter2@mail.example.com", "a@example.com", "PACETION_SMTP_URL"},
		"no host":  {"smtp://", "a@example.com", "PACETION_SMTP_URL"},
		"bad port": {"smtp://user:hunter2@mail.example.com:x", "a@example.com", "PACETION_SMTP_URL"},
		"sender":   {"smtp://user:hunter2@mail.example.com", "nobody", "PACETION_MAIL_FROM"},
	} {
		t.Run(name, func(t *testing.T) {
			m["PACETION_SMTP_URL"], m["PACETION_MAIL_FROM"] = tc.url, tc.from
			_, err := loadApp(env(m))
			if err == nil || !strings.Contains(err.Error(), tc.names) {
				t.Fatalf("want an error naming %s, got %v", tc.names, err)
			}
			if strings.Contains(err.Error(), "hunter2") {
				t.Errorf("the error shows the password: %v", err)
			}
		})
	}
}

func TestLoadAppReadsFileSettings(t *testing.T) {
	m := validApp()
	cfg, err := loadApp(env(m))
	if err != nil || cfg.MaxFileBytes != 50<<20 || cfg.S3 != nil {
		t.Fatalf("by default %d bytes, %+v, %v", cfg.MaxFileBytes, cfg.S3, err)
	}
	m["PACETION_MAX_FILE_MB"] = "200"
	m["PACETION_S3_ENDPOINT"], m["PACETION_S3_BUCKET"] = "https://minio.example.com:9000/", "files"
	m["PACETION_S3_ACCESS_KEY"], m["PACETION_S3_SECRET_KEY"] = "access", "hunter2"
	if cfg, err = loadApp(env(m)); err != nil {
		t.Fatal(err)
	}
	if cfg.MaxFileBytes != 200<<20 || cfg.S3.Endpoint.String() != "https://minio.example.com:9000" || cfg.S3.Region != "us-east-1" || cfg.S3.Bucket != "files" || cfg.S3.SecretKey != "hunter2" {
		t.Errorf("got %d bytes, %+v", cfg.MaxFileBytes, cfg.S3)
	}
	for name, tc := range map[string]struct{ key, value, names string }{
		"no size":        {"PACETION_MAX_FILE_MB", "0", "PACETION_MAX_FILE_MB"},
		"unit":           {"PACETION_MAX_FILE_MB", "50MB", "PACETION_MAX_FILE_MB"},
		"huge":           {"PACETION_MAX_FILE_MB", "99999999999", "PACETION_MAX_FILE_MB"},
		"no bucket":      {"PACETION_S3_BUCKET", "", "PACETION_S3_BUCKET"},
		"no key":         {"PACETION_S3_SECRET_KEY", "", "PACETION_S3_SECRET_KEY"},
		"no scheme":      {"PACETION_S3_ENDPOINT", "minio.example.com:9000", "PACETION_S3_ENDPOINT"},
		"bucket in path": {"PACETION_S3_ENDPOINT", "https://minio.example.com/files", "PACETION_S3_ENDPOINT"},
	} {
		t.Run(name, func(t *testing.T) {
			changed := maps.Clone(m)
			changed[tc.key] = tc.value
			_, err := loadApp(env(changed))
			if err == nil || !strings.Contains(err.Error(), tc.names) {
				t.Fatalf("want an error naming %s, got %v", tc.names, err)
			}
			if strings.Contains(err.Error(), "hunter2") {
				t.Errorf("the error shows the key: %v", err)
			}
		})
	}
}

func TestAllowedPrivateAddresses(t *testing.T) {
	for value, want := range map[string]string{
		"": "[]", " 10.0.0.5 ,192.168.3.4/16,fd00::1 ": "[10.0.0.5/32 192.168.0.0/16 fd00::1/128]",
	} {
		m := validApp()
		m["PACETION_ALLOWED_PRIVATE_ADDRESSES"] = value
		cfg, err := loadApp(env(m))
		if got := fmt.Sprint(cfg.PrivateAddresses); err != nil || got != want {
			t.Errorf("%q is read as %s (%v), want %s", value, got, err, want)
		}
	}
}

// E17-REQ-01: the mode is on or off, and never half on.
func TestLoadCloud(t *testing.T) {
	const publishable, secret, webhook = "PACETION_CLERK_PUBLISHABLE_KEY", "PACETION_CLERK_SECRET_KEY", "PACETION_CLERK_WEBHOOK_SECRET"
	key := func(prefix, host string) string { return prefix + base64.StdEncoding.EncodeToString([]byte(host)) }
	valid := func() map[string]string {
		m := validApp()
		m[publishable] = key("pk_test_", "clerk.example.com$")
		m[secret] = "sk_test_hunter2"
		m[webhook] = "whsec_" + base64.StdEncoding.EncodeToString([]byte("hunter2hunter2"))
		return m
	}
	if cfg, err := loadApp(env(validApp())); err != nil || cfg.Cloud != nil {
		t.Fatalf("cloud mode is on without a setting: %+v, %v", cfg.Cloud, err)
	}
	cfg, err := loadApp(env(valid()))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Cloud == nil || cfg.Cloud.Issuer != "https://clerk.example.com" || cfg.Cloud.APIURL != "https://api.clerk.com" {
		t.Errorf("got %+v", cfg.Cloud)
	}
	for name, tc := range map[string]struct{ key, value, want string }{
		"no publishable key":     {publishable, "", publishable},
		"no secret key":          {secret, "", secret},
		"no webhook secret":      {webhook, "", webhook},
		"keys swapped":           {publishable, "sk_test_hunter2", publishable},
		"not base64":             {publishable, "pk_test_***", publishable},
		"no end":                 {publishable, key("pk_test_", "clerk.example.com"), publishable},
		"more than a host":       {publishable, key("pk_test_", "clerk.example.com; script-src *$"), publishable},
		"live and test":          {publishable, key("pk_live_", "clerk.example.com$"), "both"},
		"not a secret key":       {secret, "hunter2", secret},
		"not a signing secret":   {webhook, "hunter2", webhook},
		"empty signing secret":   {webhook, "whsec_", webhook},
		"API without encryption": {"PACETION_CLERK_API_URL", "http://api.clerk.com", "PACETION_CLERK_API_URL"},
		"also a demo":            {"PACETION_DEMO", "true", "PACETION_DEMO"},
	} {
		m := valid()
		m[tc.key] = tc.value
		_, err := loadApp(env(m))
		if err == nil || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "hunter2") {
			t.Errorf("%s: %v", name, err)
		}
	}
	m := validApp()
	m["PACETION_CLERK_API_URL"] = "https://api.clerk.com"
	if _, err := loadApp(env(m)); err == nil || !strings.Contains(err.Error(), publishable) || !strings.Contains(err.Error(), secret) || !strings.Contains(err.Error(), webhook) {
		t.Errorf("only the address of the API: %v", err)
	}
}

// E10-REQ-15: an installation from before the collab service needs no new variable.
func TestTheInternalSecretComesFromTheVariableOrTheFile(t *testing.T) {
	m := validApp()
	if cfg, err := loadApp(env(m)); err != nil || cfg.InternalSecret != m["PACETION_INTERNAL_SECRET"] || cfg.CollabURL != nil || cfg.InternalListenAddr != ":8090" {
		t.Errorf("got %+v, %v", cfg, err)
	}
	file := filepath.Join(t.TempDir(), "secret")
	m["PACETION_INTERNAL_SECRET"], m["PACETION_INTERNAL_SECRET_FILE"], m["PACETION_COLLAB_URL"] = "", file, "http://collab:8081/"
	if cfg, err := loadApp(env(m)); err != nil || cfg.InternalSecret != "" || cfg.CollabURL.String() != "http://collab:8081" {
		t.Errorf("without a file: %+v, %v", cfg, err)
	}
	secret := strings.Repeat("f", 40)
	for content, bad := range map[string]bool{secret + "\n": false, "short": true, "": true} {
		if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		cfg, err := loadApp(env(m))
		if bad != (err != nil) || !bad && cfg.InternalSecret != secret {
			t.Errorf("with %q in the file: %q, %v", content, cfg.InternalSecret, err)
		}
	}

	// migrate only makes one when the variable has none.
	m["PACETION_OWNER_DATABASE_URL"] = "postgres://owner@db/pacetion"
	if cfg, err := loadMigrate(env(m)); err != nil || cfg.SecretFile != file {
		t.Errorf("migrate makes %q, %v", cfg.SecretFile, err)
	}
	m["PACETION_INTERNAL_SECRET"] = secret
	if cfg, err := loadMigrate(env(m)); err != nil || cfg.SecretFile != "" {
		t.Errorf("migrate makes %q although the variable is set, %v", cfg.SecretFile, err)
	}
}
