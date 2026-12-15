package model

// ClickHouseConfig represents ClickHouse connection parameters
type ClickHouseConfig struct {
	Protocol string `json:"protocol"` // "http" or "native"
	Host     string `json:"host"`
	Port     int    `json:"port"`     // Default 8123 for http, 9000 for native
	Database string `json:"database"` // Default "default"
	Username string `json:"username"`
	Password string `json:"password"`
	Secure   bool   `json:"secure"`   // Use TLS/HTTPS
}

// ClickHouseConfigResponse represents masked config for frontend view
type ClickHouseConfigResponse struct {
	Protocol    string `json:"protocol"`
	Host        string `json:"host"`
	Port        int    `json:"port"`
	Database    string `json:"database"`
	Username    string `json:"username"`
	HasPassword bool   `json:"has_password"`
	Secure      bool   `json:"secure"`
	Connected   bool   `json:"connected"`
	Version     string `json:"version"`
	LatencyMs   int64  `json:"latency_ms"`
	LastError   string `json:"last_error,omitempty"`
}

// MCPConfig holds the AI access (MCP endpoint) switch and its access token.
// Only the SHA-256 of the token is stored; the plaintext is shown once on creation.
type MCPConfig struct {
	Enabled        bool   `json:"enabled"`
	TokenHash      string `json:"token_hash"`
	TokenHint      string `json:"token_hint"`       // last 4 characters, for recognition in the UI
	TokenCreatedAt string `json:"token_created_at"` // RFC3339
}

// MCPSettingsResponse is the masked MCP state for the settings page
type MCPSettingsResponse struct {
	Enabled        bool     `json:"enabled"`
	HasToken       bool     `json:"has_token"`
	TokenHint      string   `json:"token_hint"`
	TokenCreatedAt string   `json:"token_created_at"`
	EndpointPath   string   `json:"endpoint_path"`
	Tools          []string `json:"tools"`
}

// RollupConfig controls the optional hourly pre-aggregation kept in ClickHouse.
type RollupConfig struct {
	Enabled      bool `json:"enabled"`
	BackfillDays int  `json:"backfill_days"` // how far back the panel builds and keeps using the rollup
}

// AppConfig represents general system configuration
type AppConfig struct {
	Port         int              `json:"port"`
	JWTSecret    string           `json:"jwt_secret"`
	AdminUser    string           `json:"admin_user"`
	AdminPassHash string          `json:"admin_pass_hash"`
	ClickHouse   ClickHouseConfig `json:"clickhouse"`
	MCP          MCPConfig        `json:"mcp"`
	Rollup       RollupConfig     `json:"rollup"`
}
