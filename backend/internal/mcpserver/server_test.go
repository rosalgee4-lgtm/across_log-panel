package mcpserver_test

import (
	"context"
	"crypto/rand"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"access-log-analytics/internal/config"
	"access-log-analytics/internal/mcpserver"
	"access-log-analytics/internal/middleware"
	"access-log-analytics/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type bearer string

func (b bearer) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	req.Header.Set("Authorization", "Bearer "+string(b))
	return http.DefaultTransport.RoundTrip(req)
}

const initializeBody = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"0"}}}`

func TestEndpointAccessAndTools(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("ADMIN_USER", "fixture-user")
	t.Setenv("ADMIN_PASSWORD", rand.Text())
	t.Setenv("JWT_SECRET", "")
	if _, err := config.InitConfig(); err != nil {
		t.Fatal(err)
	}

	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Any(mcpserver.EndpointPath, middleware.MCPAuthMiddleware(),
		gin.WrapH(mcpserver.NewHandler(service.NewStatsService(), service.NewLogService(), service.NewUserIPService())))
	ts := httptest.NewServer(router)
	defer ts.Close()
	endpoint := ts.URL + mcpserver.EndpointPath

	status := func(token string) int {
		t.Helper()
		req, _ := http.NewRequest(http.MethodPost, endpoint, strings.NewReader(initializeBody))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res.StatusCode
	}

	if got := status(""); got != http.StatusNotFound {
		t.Fatalf("endpoint reachable before being enabled: %d", got)
	}
	token, err := config.GenerateMCPToken()
	if err != nil {
		t.Fatal(err)
	}
	if got := status(token); got != http.StatusNotFound {
		t.Fatalf("a token alone enabled the endpoint: %d", got)
	}
	if err := config.SetMCPEnabled(true); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"", "wrong", token + "x", config.GetConfig().JWTSecret} {
		if got := status(bad); got != http.StatusUnauthorized {
			t.Fatalf("token %q accepted or mishandled: %d", bad, got)
		}
	}
	if got := status(token); got != http.StatusOK {
		t.Fatalf("valid token rejected: %d", got)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "0"}, nil)
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint:             endpoint,
		HTTPClient:           &http.Client{Transport: bearer(token)},
		DisableStandaloneSSE: true,
	}, nil)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer session.Close()

	listed, err := session.ListTools(ctx, nil)
	if err != nil {
		t.Fatalf("list tools: %v", err)
	}
	var names []string
	for _, tool := range listed.Tools {
		names = append(names, tool.Name)
		if tool.Annotations == nil || !tool.Annotations.ReadOnlyHint {
			t.Errorf("%s is not marked read-only", tool.Name)
		}
		schema, _ := tool.InputSchema.(map[string]any)
		props, _ := schema["properties"].(map[string]any)
		if _, ok := props["preset"]; !ok {
			t.Errorf("%s input schema lacks the shared time range: %v", tool.Name, schema)
		}
	}
	want := mcpserver.ToolNames()
	slices.Sort(names)
	slices.Sort(want)
	if !slices.Equal(names, want) {
		t.Fatalf("served tools %v differ from advertised %v", names, want)
	}

	// No ClickHouse in unit tests: a query must come back as a tool error, not a transport failure.
	res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "top_hosts", Arguments: map[string]any{"preset": "1h"}})
	if err != nil {
		t.Fatalf("call top_hosts: %v", err)
	}
	if !res.IsError {
		t.Fatal("query without a database did not report an error")
	}
	// Arguments are validated before any query runs.
	for name, args := range map[string]map[string]any{
		"traffic_overview":  {"preset": "30d", "interval": "5m"},
		"domain_lookup":     {"domain": "example.com", "mode": "regex"},
		"query_logs":        {"start_time": "2026-01-02 00:00:00", "end_time": "2026-01-01 00:00:00"},
		"user_ip_locations": {"preset": "1h", "sort_by": "province"},
	} {
		res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			t.Fatalf("call %s: %v", name, err)
		}
		text := ""
		if len(res.Content) > 0 {
			if tc, ok := res.Content[0].(*mcp.TextContent); ok {
				text = tc.Text
			}
		}
		if !res.IsError || strings.Contains(text, "ClickHouse") {
			t.Errorf("%s accepted invalid arguments %v: %q", name, args, text)
		}
	}

	if err := config.RevokeMCPToken(); err != nil {
		t.Fatal(err)
	}
	if got := status(token); got != http.StatusNotFound {
		t.Fatalf("revoked token still reaches the endpoint: %d", got)
	}
}
