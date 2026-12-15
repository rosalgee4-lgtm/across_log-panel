package config

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"time"

	"access-log-analytics/internal/model"
)

// MCPTokenPrefix makes a leaked token recognizable in logs and secret scanners.
const MCPTokenPrefix = "alat_"

var ErrMCPTokenRequired = errors.New("请先生成访问令牌，再启用 AI 接入")

func hashMCPToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// GetMCPConfig returns the current MCP settings (token hash included; never send it to clients).
func GetMCPConfig() model.MCPConfig {
	configMutex.RLock()
	defer configMutex.RUnlock()
	return globalConfig.MCP
}

// GenerateMCPToken replaces the access token and returns the plaintext, which is not stored.
// The previous token stops working immediately; the enabled switch is left as it was.
func GenerateMCPToken() (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	token := MCPTokenPrefix + hex.EncodeToString(raw)

	configMutex.Lock()
	defer configMutex.Unlock()
	next := *globalConfig
	next.MCP.TokenHash = hashMCPToken(token)
	next.MCP.TokenHint = token[len(token)-4:]
	next.MCP.TokenCreatedAt = time.Now().UTC().Format(time.RFC3339)
	if err := saveConfig(next); err != nil {
		return "", err
	}
	*globalConfig = next
	return token, nil
}

// SetMCPEnabled turns the MCP endpoint on or off. It cannot be on without a token.
func SetMCPEnabled(enabled bool) error {
	configMutex.Lock()
	defer configMutex.Unlock()
	if enabled && globalConfig.MCP.TokenHash == "" {
		return ErrMCPTokenRequired
	}
	next := *globalConfig
	next.MCP.Enabled = enabled
	if err := saveConfig(next); err != nil {
		return err
	}
	*globalConfig = next
	return nil
}

// RevokeMCPToken deletes the token and turns the endpoint off.
func RevokeMCPToken() error {
	configMutex.Lock()
	defer configMutex.Unlock()
	next := *globalConfig
	next.MCP = model.MCPConfig{}
	if err := saveConfig(next); err != nil {
		return err
	}
	*globalConfig = next
	return nil
}

// VerifyMCPToken reports whether token is the current access token.
// The token is 256 random bits, so a plain SHA-256 comparison is sufficient.
func VerifyMCPToken(token string) bool {
	stored := GetMCPConfig().TokenHash
	if stored == "" || token == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(hashMCPToken(token)), []byte(stored)) == 1
}
