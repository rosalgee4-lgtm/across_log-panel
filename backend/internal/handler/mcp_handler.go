package handler

import (
	"errors"
	"net/http"

	"access-log-analytics/internal/config"
	"access-log-analytics/internal/mcpserver"
	"access-log-analytics/internal/model"
	"access-log-analytics/internal/repository"
	"github.com/gin-gonic/gin"
)

// MCPHandler manages the AI access (MCP endpoint) settings. These routes sit behind
// the admin login; the MCP endpoint itself is served by mcpserver.
type MCPHandler struct {
	auditRepo *repository.AuditRepository
}

func NewMCPHandler() *MCPHandler {
	return &MCPHandler{auditRepo: repository.GetAuditRepo()}
}

func mcpSettings() model.MCPSettingsResponse {
	cfg := config.GetMCPConfig()
	return model.MCPSettingsResponse{
		Enabled:        cfg.Enabled,
		HasToken:       cfg.TokenHash != "",
		TokenHint:      cfg.TokenHint,
		TokenCreatedAt: cfg.TokenCreatedAt,
		EndpointPath:   mcpserver.EndpointPath,
		Tools:          mcpserver.ToolNames(),
	}
}

func (h *MCPHandler) record(c *gin.Context, details string) {
	h.auditRepo.Record(c.GetString("username"), c.ClientIP(), "UPDATE_MCP", "AI 接入 (MCP)", details, 0)
}

// GetSettings handles GET /api/v1/settings/mcp
func (h *MCPHandler) GetSettings(c *gin.Context) {
	c.JSON(http.StatusOK, mcpSettings())
}

// UpdateSettings handles POST /api/v1/settings/mcp
func (h *MCPHandler) UpdateSettings(c *gin.Context) {
	var req struct {
		Enabled *bool `json:"enabled" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数无效"})
		return
	}
	if err := config.SetMCPEnabled(*req.Enabled); err != nil {
		if errors.Is(err, config.ErrMCPTokenRequired) {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "保存配置失败: " + err.Error()})
		return
	}
	if *req.Enabled {
		h.record(c, "已启用")
	} else {
		h.record(c, "已停用")
	}
	c.JSON(http.StatusOK, mcpSettings())
}

// GenerateToken handles POST /api/v1/settings/mcp/token.
// The plaintext token appears only in this response.
func (h *MCPHandler) GenerateToken(c *gin.Context) {
	token, err := config.GenerateMCPToken()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "生成访问令牌失败: " + err.Error()})
		return
	}
	h.record(c, "已生成新的访问令牌，旧令牌失效")
	c.JSON(http.StatusOK, gin.H{"token": token, "settings": mcpSettings()})
}

// RevokeToken handles DELETE /api/v1/settings/mcp/token
func (h *MCPHandler) RevokeToken(c *gin.Context) {
	if err := config.RevokeMCPToken(); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "吊销访问令牌失败: " + err.Error()})
		return
	}
	h.record(c, "已吊销访问令牌并停用")
	c.JSON(http.StatusOK, mcpSettings())
}
