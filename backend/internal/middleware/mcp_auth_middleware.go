package middleware

import (
	"net/http"
	"strings"

	"access-log-analytics/internal/config"
	"access-log-analytics/internal/mcpserver"
	"github.com/gin-gonic/gin"
)

// MCPAuthMiddleware guards the MCP endpoint with its own bearer token, separate from
// the admin login. While AI access is switched off the endpoint does not exist.
func MCPAuthMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		if !config.GetMCPConfig().Enabled {
			c.AbortWithStatusJSON(http.StatusNotFound, gin.H{"error": "MCP 接口未启用，请在「系统设置 → AI 接入」中开启"})
			return
		}

		token, ok := strings.CutPrefix(c.GetHeader("Authorization"), "Bearer ")
		if !ok || !config.VerifyMCPToken(strings.TrimSpace(token)) {
			c.Header("WWW-Authenticate", `Bearer realm="mcp"`)
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "访问令牌无效或缺失，请使用 Authorization: Bearer <令牌>"})
			return
		}

		// Overwrite whatever the client sent so the audit log cannot be spoofed.
		c.Request.Header.Set(mcpserver.ClientIPHeader, c.ClientIP())
		c.Next()
	}
}
