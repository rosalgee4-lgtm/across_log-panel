package config

import (
	"crypto/rand"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"access-log-analytics/internal/model"
)

// An installation upgraded from the first public releases: the .env still carries the
// published signing key and default password, and config.json may carry the other key.
func TestPublishedSecretsAreNotUsed(t *testing.T) {
	for _, saved := range []string{"", "access-log-analytics-secret-key-2026"} {
		t.Chdir(t.TempDir())
		t.Setenv("ADMIN_USER", "admin")
		t.Setenv("ADMIN_PASSWORD", LegacyDefaultPassword)
		t.Setenv("JWT_SECRET", "access-log-analytics-key-2026-production")
		if saved != "" {
			data, _ := json.Marshal(model.AppConfig{JWTSecret: saved})
			_ = os.MkdirAll(filepath.Dir(configPath), 0700)
			if err := os.WriteFile(configPath, data, 0600); err != nil {
				t.Fatal(err)
			}
		}
		cfg, err := InitConfig()
		if err != nil {
			t.Fatal(err)
		}
		if isPublishedJWTSecret(cfg.JWTSecret) || len(cfg.JWTSecret) != 64 {
			t.Fatalf("published signing key still in use (saved=%q): %q", saved, cfg.JWTSecret)
		}
		first := cfg.JWTSecret
		// The replacement is persisted, so sessions survive the next restart.
		if cfg, err = InitConfig(); err != nil || cfg.JWTSecret != first {
			t.Fatalf("replacement key not stable across restarts: %v", err)
		}
		if !UsesLegacyDefaultPassword() {
			t.Fatal("default password not detected")
		}
		if err := ConfigureAdmin("admin", rand.Text()); err != nil {
			t.Fatal(err)
		}
		if UsesLegacyDefaultPassword() {
			t.Fatal("still flagged after the account was reset")
		}
	}

	// A key the operator chose is kept as is.
	t.Chdir(t.TempDir())
	own := rand.Text() + rand.Text()
	t.Setenv("ADMIN_PASSWORD", rand.Text())
	t.Setenv("JWT_SECRET", own)
	if cfg, err := InitConfig(); err != nil || cfg.JWTSecret != own {
		t.Fatalf("operator-supplied key replaced: %v", err)
	}
}

func TestTrustedProxies(t *testing.T) {
	for value, want := range map[string][]string{
		"":                           {"127.0.0.1", "::1"},
		"none":                       nil,
		" None ":                     nil,
		"10.0.0.0/8, 192.168.1.10 ,": {"10.0.0.0/8", "192.168.1.10"},
	} {
		t.Setenv("TRUSTED_PROXIES", value)
		if got := TrustedProxies(); !slices.Equal(got, want) {
			t.Errorf("TRUSTED_PROXIES=%q -> %v, want %v", value, got, want)
		}
	}
}

func TestStoredPasswordOnlyForTheSavedConnection(t *testing.T) {
	saved := model.ClickHouseConfig{Protocol: "http", Host: "127.0.0.1", Port: 8123, Username: "default", Password: "stored", Secure: true}
	same := saved
	same.Password = ""

	change := func(f func(*model.ClickHouseConfig)) model.ClickHouseConfig {
		c := same
		f(&c)
		return c
	}
	if got := withStoredPassword(saved, same); got.Password != "stored" {
		t.Fatal("blank password must keep the saved one for the same connection")
	}
	if got := withStoredPassword(saved, change(func(c *model.ClickHouseConfig) { c.Host = " 127.0.0.1 "; c.Protocol = "" })); got.Password != "stored" {
		t.Fatal("whitespace and the default protocol must not count as a different connection")
	}
	if got := withStoredPassword(saved, change(func(c *model.ClickHouseConfig) { c.Database = "other" })); got.Password != "stored" {
		t.Fatal("changing only the database must keep the saved password")
	}
	for name, other := range map[string]model.ClickHouseConfig{
		"host":      change(func(c *model.ClickHouseConfig) { c.Host = "db.attacker.example" }),
		"port":      change(func(c *model.ClickHouseConfig) { c.Port = 18099 }),
		"username":  change(func(c *model.ClickHouseConfig) { c.Username = "other" }),
		"protocol":  change(func(c *model.ClickHouseConfig) { c.Protocol = "native" }),
		"tls off":   change(func(c *model.ClickHouseConfig) { c.Secure = false }),
		"host:port": change(func(c *model.ClickHouseConfig) { c.Host = "127.0.0.1:18099" }),
	} {
		if got := withStoredPassword(saved, other); got.Password != "" {
			t.Errorf("saved password would be sent after changing %s", name)
		}
	}
	explicit := change(func(c *model.ClickHouseConfig) { c.Host = "db.example"; c.Password = "typed" })
	if got := withStoredPassword(saved, explicit); got.Password != "typed" {
		t.Fatal("a typed password must be used as is")
	}

	// The same rule applies when saving.
	t.Chdir(t.TempDir())
	t.Setenv("ADMIN_USER", "fixture-user")
	t.Setenv("ADMIN_PASSWORD", rand.Text())
	t.Setenv("JWT_SECRET", "")
	if _, err := InitConfig(); err != nil {
		t.Fatal(err)
	}
	if err := SaveClickHouseConfig(saved); err != nil {
		t.Fatal(err)
	}
	if !StoredClickHousePasswordWithheld(change(func(c *model.ClickHouseConfig) { c.Host = "db.attacker.example" })) || StoredClickHousePasswordWithheld(same) {
		t.Fatal("withheld-password detection is wrong")
	}
	if err := SaveClickHouseConfig(change(func(c *model.ClickHouseConfig) { c.Host = "db.attacker.example" })); err != nil {
		t.Fatal(err)
	}
	if got := GetConfig().ClickHouse; got.Host != "db.attacker.example" || got.Password != "" {
		t.Fatalf("saved password carried over to another host: %+v", got)
	}
}
