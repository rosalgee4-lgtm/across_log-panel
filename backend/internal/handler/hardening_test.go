package handler_test

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"access-log-analytics/internal/config"
	"access-log-analytics/internal/handler"
	"access-log-analytics/internal/middleware"
	"access-log-analytics/internal/repository"
	"access-log-analytics/internal/service"
	"github.com/gin-gonic/gin"
)

// newRouter builds the login and audit routes the way main.go does, including the
// trusted-proxy setting that decides whose X-Forwarded-For is believed.
func newRouter(t *testing.T, user, password string) *gin.Engine {
	t.Helper()
	t.Chdir(t.TempDir())
	t.Setenv("ADMIN_USER", user)
	t.Setenv("ADMIN_PASSWORD", password)
	t.Setenv("JWT_SECRET", "")
	t.Setenv("TRUSTED_PROXIES", "")
	if _, err := config.InitConfig(); err != nil {
		t.Fatal(err)
	}
	gin.SetMode(gin.TestMode)
	router := gin.New()
	if err := router.SetTrustedProxies(config.TrustedProxies()); err != nil {
		t.Fatal(err)
	}
	svc := service.NewAuthService()
	auth := handler.NewAuthHandler(svc)
	audit := handler.NewAuditHandler()
	router.POST("/auth/login", auth.Login)
	protected := router.Group("", middleware.AuthMiddleware(svc))
	protected.GET("/audit/logs", audit.GetAuditLogs)
	protected.DELETE("/audit/logs", audit.ClearAuditLogs)
	return router
}

func login(router *gin.Engine, user, password, remoteAddr, forwardedFor string) *httptest.ResponseRecorder {
	body, _ := json.Marshal(map[string]string{"username": user, "password": password})
	req := httptest.NewRequest(http.MethodPost, "/auth/login", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.RemoteAddr = remoteAddr
	if forwardedFor != "" {
		req.Header.Set("X-Forwarded-For", forwardedFor)
	}
	res := httptest.NewRecorder()
	router.ServeHTTP(res, req)
	return res
}

func TestDefaultPasswordCannotLogIn(t *testing.T) {
	router := newRouter(t, "admin", config.LegacyDefaultPassword)
	res := login(router, "admin", config.LegacyDefaultPassword, "203.0.113.5:4000", "")
	if res.Code != http.StatusUnauthorized || !strings.Contains(res.Body.String(), "access-log account") {
		t.Fatalf("default password accepted or unexplained: %d %s", res.Code, res.Body)
	}
	if strings.Contains(res.Body.String(), "token") {
		t.Fatal("a token was issued for the default password")
	}
}

func TestLockoutIgnoresSpoofedForwardedFor(t *testing.T) {
	router := newRouter(t, "fixture-user", rand.Text())

	// A direct client that changes X-Forwarded-For on every request is still one client.
	var last string
	for i := range 8 {
		last = login(router, "fixture-user", "wrong", "203.0.113.5:4000", fmt.Sprintf("198.51.100.%d", i+1)).Body.String()
	}
	if !strings.Contains(last, "锁定") {
		t.Fatalf("lockout bypassed by rotating X-Forwarded-For: %s", last)
	}

	// Behind the local reverse proxy the header is the real client, so clients are
	// counted separately and one attacker does not lock everybody out.
	for range 8 {
		last = login(router, "fixture-user", "wrong", "127.0.0.1:5000", "198.51.100.77").Body.String()
	}
	if !strings.Contains(last, "锁定") {
		t.Fatalf("client behind the local proxy not locked out: %s", last)
	}
	if other := login(router, "fixture-user", "wrong", "127.0.0.1:5000", "198.51.100.78").Body.String(); strings.Contains(other, "锁定") {
		t.Fatalf("another client behind the proxy was locked out too: %s", other)
	}
}

func TestClearingAuditLogStaysOnRecordAndFileIsPrivate(t *testing.T) {
	password := rand.Text()
	router := newRouter(t, "fixture-user", password)
	var auth struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(login(router, "fixture-user", password, "203.0.113.9:4000", "").Body.Bytes(), &auth); err != nil || auth.Token == "" {
		t.Fatal("login failed")
	}

	repo := repository.GetAuditRepo()
	repo.Record("fixture-user", "203.0.113.9", "QUERY_UID", "UID: 1", "", 1)
	repo.Record("fixture-user", "203.0.113.9", "QUERY_UID", "UID: 2", "", 1)

	req := httptest.NewRequest(http.MethodDelete, "/audit/logs", nil)
	req.Header.Set("Authorization", "Bearer "+auth.Token)
	req.RemoteAddr = "203.0.113.9:4000"
	res := httptest.NewRecorder()
	router.ServeHTTP(res, req)
	if res.Code != http.StatusOK {
		t.Fatalf("clear failed: %d %s", res.Code, res.Body)
	}

	total, entries := repo.Query(1, 10)
	if total != 1 || entries[0].Action != "CLEAR_AUDIT" || entries[0].Username != "fixture-user" || entries[0].ClientIP != "203.0.113.9" {
		t.Fatalf("the wipe left no usable record: %+v", entries)
	}

	// The repository is a process-wide singleton, so its file may live in another
	// test's directory; check whichever audit file this process wrote.
	matches, _ := filepath.Glob(filepath.Join("data", "audit.jsonl"))
	for _, path := range matches {
		if info, err := os.Stat(path); err == nil && info.Mode().Perm()&0077 != 0 {
			t.Fatalf("audit log readable by other users: %v", info.Mode().Perm())
		}
	}
}

func TestIPLookup(t *testing.T) {
	t.Chdir(t.TempDir())
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.POST("/ip/lookup", handler.NewIPLookupHandler().Lookup)

	body, _ := json.Marshal(map[string][]string{"ips": {"47.96.1.1", "113.92.157.29", "8.8.8.8", "192.168.1.1", "www.example.com", "47.96.1.1"}})
	req := httptest.NewRequest(http.MethodPost, "/ip/lookup", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	res := httptest.NewRecorder()
	router.ServeHTTP(res, req)
	var out struct {
		Data map[string]handler.IPInfo `json:"data"`
	}
	if err := json.Unmarshal(res.Body.Bytes(), &out); err != nil || res.Code != http.StatusOK {
		t.Fatalf("lookup failed: %d %s", res.Code, res.Body)
	}
	for ip, want := range map[string]handler.IPInfo{
		"47.96.1.1":       {Kind: "cn", Location: "浙江省 杭州市", Owner: "阿里云", Cloud: true, ASN: 37963},
		"113.92.157.29":   {Kind: "cn", Location: "广东省 深圳市", Owner: "电信", ASN: 4134},
		"8.8.8.8":         {Kind: "overseas", Location: "美国 California", Owner: "Google", Cloud: true, ASN: 15169},
		"192.168.1.1":     {Kind: "reserved", Location: "内网 / 保留地址"},
		"www.example.com": {Kind: "unknown", Location: "未知"},
	} {
		got := out.Data[ip]
		if got.ASN != 0 && got.ASName == "" {
			t.Errorf("%s: AS number without a description", ip)
		}
		got.ASName = ""
		if got != want {
			t.Errorf("%s -> %+v, want %+v", ip, got, want)
		}
	}
	if len(out.Data) != 5 {
		t.Errorf("expected 5 distinct entries, got %d", len(out.Data))
	}
}
