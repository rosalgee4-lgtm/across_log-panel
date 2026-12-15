package handler

import (
	"net/http"
	"strconv"
	"strings"

	"access-log-analytics/internal/service"
	"github.com/gin-gonic/gin"
)

type UserIPHandler struct {
	userIPSvc *service.UserIPService
}

func NewUserIPHandler(userIPSvc *service.UserIPService) *UserIPHandler {
	return &UserIPHandler{userIPSvc: userIPSvc}
}

// GetUserIPs handles GET /api/v1/stats/user-ips
func (h *UserIPHandler) GetUserIPs(c *gin.Context) {
	q := service.UserIPQuery{
		StartTime:     c.Query("start_time"),
		EndTime:       c.Query("end_time"),
		Preset:        c.Query("preset"),
		CrossOnly:     c.Query("cross_only") == "1" || c.Query("cross_only") == "true",
		ConfirmedOnly: c.Query("confirmed_only") == "1" || c.Query("confirmed_only") == "true",
		Region:        strings.TrimSpace(c.Query("region")),
		SortBy:        c.Query("sort_by"),
	}
	q.Page, _ = strconv.Atoi(c.DefaultQuery("page", "1"))
	q.PageSize, _ = strconv.Atoi(c.DefaultQuery("page_size", "50"))
	if q.PageSize > 200 {
		q.PageSize = 200
	}
	if uidStr := strings.TrimSpace(c.Query("uid")); uidStr != "" {
		uid, err := strconv.ParseInt(uidStr, 10, 64)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "无效的 UID 格式"})
			return
		}
		q.UserID = &uid
	}

	resp, err := h.userIPSvc.Query(c.Request.Context(), q, c.GetString("username"), c.ClientIP())
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "获取用户 IP 归属失败: " + err.Error()})
		return
	}
	c.JSON(http.StatusOK, resp)
}
