package config

import (
	"os"
	"strings"

	"access-log-analytics/internal/model"
	"golang.org/x/crypto/bcrypt"
)

// The first two public releases shipped these values in the source and in the .env
// written by install.sh. Installations upgraded from them may still carry them, so
// they are treated as compromised: the keys are never used for signing, and the
// password cannot be used to log in.
var publishedJWTSecrets = map[string]bool{
	"access-log-analytics-secret-key-2026":     true,
	"access-log-analytics-key-2026-production": true,
}

// LegacyDefaultPassword is the administrator password those releases installed.
const LegacyDefaultPassword = "admin123"

func isPublishedJWTSecret(secret string) bool { return publishedJWTSecrets[secret] }

// UsesLegacyDefaultPassword reports whether the administrator password is still the
// published default. Such an account must be reset with `access-log account`.
func UsesLegacyDefaultPassword() bool {
	configMutex.RLock()
	hash := globalConfig.AdminPassHash
	configMutex.RUnlock()
	return hash != "" && bcrypt.CompareHashAndPassword([]byte(hash), []byte(LegacyDefaultPassword)) == nil
}

// TrustedProxies lists the reverse proxies whose X-Forwarded-For header is believed
// when working out a client's IP (used for the login lockout and the audit log).
// Only a proxy on this machine is trusted by default; TRUSTED_PROXIES overrides it
// with a comma-separated list of IPs or CIDR ranges, or "none" to trust nobody.
func TrustedProxies() []string {
	raw := strings.TrimSpace(os.Getenv("TRUSTED_PROXIES"))
	if raw == "" {
		return []string{"127.0.0.1", "::1"}
	}
	if strings.EqualFold(raw, "none") {
		return nil
	}
	var proxies []string
	for _, p := range strings.Split(raw, ",") {
		if p = strings.TrimSpace(p); p != "" {
			proxies = append(proxies, p)
		}
	}
	return proxies
}

// sameClickHouseTarget reports whether next addresses the same server and account as
// current, over a channel that is at least as protected.
func sameClickHouseTarget(current, next model.ClickHouseConfig) bool {
	protocol := func(p string) string {
		if p = strings.ToLower(strings.TrimSpace(p)); p == "" {
			return "http"
		}
		return p
	}
	return strings.EqualFold(strings.TrimSpace(current.Host), strings.TrimSpace(next.Host)) &&
		current.Port == next.Port &&
		strings.TrimSpace(current.Username) == strings.TrimSpace(next.Username) &&
		protocol(current.Protocol) == protocol(next.Protocol) &&
		!(current.Secure && !next.Secure)
}

func withStoredPassword(current, next model.ClickHouseConfig) model.ClickHouseConfig {
	if next.Password == "" && sameClickHouseTarget(current, next) {
		next.Password = current.Password
	}
	return next
}

// WithStoredClickHousePassword fills in the saved ClickHouse password when the form
// left it blank, but only for the server and account it was saved for. Pointing the
// form at another host, port, user or protocol, or switching TLS off, never sends
// the saved password there.
func WithStoredClickHousePassword(next model.ClickHouseConfig) model.ClickHouseConfig {
	return withStoredPassword(GetConfig().ClickHouse, next)
}

// StoredClickHousePasswordWithheld reports whether a blank password in next was left
// blank because it targets something other than the saved connection.
func StoredClickHousePasswordWithheld(next model.ClickHouseConfig) bool {
	current := GetConfig().ClickHouse
	return next.Password == "" && current.Password != "" && !sameClickHouseTarget(current, next)
}
