package handler

import (
	"fmt"
	"net/http"

	"access-log-analytics/internal/config"
	"access-log-analytics/internal/model"
	"access-log-analytics/internal/repository"
	"access-log-analytics/internal/rollup"
	"access-log-analytics/internal/utils"
	"github.com/gin-gonic/gin"
)

// RollupHandler manages the optional hourly pre-aggregation (see package rollup).
type RollupHandler struct {
	mgr       *rollup.Manager
	auditRepo *repository.AuditRepository
}

func NewRollupHandler() *RollupHandler {
	return &RollupHandler{mgr: rollup.Default(), auditRepo: repository.GetAuditRepo()}
}

func (h *RollupHandler) status(c *gin.Context) rollup.Status {
	return h.mgr.Status(c.Request.Context(), utils.FormatToShanghai)
}

// GetStatus handles GET /api/v1/settings/rollup
func (h *RollupHandler) GetStatus(c *gin.Context) {
	c.JSON(http.StatusOK, h.status(c))
}

// Update handles POST /api/v1/settings/rollup. Enabling it lets the panel create its
// rollup tables in ClickHouse and fill them from the raw log.
func (h *RollupHandler) Update(c *gin.Context) {
	var req struct {
		Enabled      *bool `json:"enabled" binding:"required"`
		BackfillDays int   `json:"backfill_days"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数无效"})
		return
	}
	if req.BackfillDays <= 0 {
		req.BackfillDays = config.GetRollupConfig().BackfillDays
	}
	if err := config.SetRollupConfig(model.RollupConfig{Enabled: *req.Enabled, BackfillDays: req.BackfillDays}); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "保存配置失败: " + err.Error()})
		return
	}
	h.mgr.Wake()
	state := "已停用"
	if *req.Enabled {
		state = fmt.Sprintf("已启用，回填最近 %d 天", config.GetRollupConfig().BackfillDays)
	}
	h.auditRepo.Record(c.GetString("username"), c.ClientIP(), "UPDATE_ROLLUP", "预聚合", state, 0)
	c.JSON(http.StatusOK, h.status(c))
}

// DropTables handles DELETE /api/v1/settings/rollup/tables: turns the feature off and
// removes the rollup tables. The raw log is not touched.
func (h *RollupHandler) DropTables(c *gin.Context) {
	cfg := config.GetRollupConfig()
	cfg.Enabled = false
	if err := config.SetRollupConfig(cfg); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "保存配置失败: " + err.Error()})
		return
	}
	if err := h.mgr.DropTables(c.Request.Context()); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "删除预聚合表失败: " + err.Error()})
		return
	}
	h.auditRepo.Record(c.GetString("username"), c.ClientIP(), "UPDATE_ROLLUP", "预聚合", "已停用并删除预聚合表", 0)
	c.JSON(http.StatusOK, h.status(c))
}
