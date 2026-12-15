package handler

import (
	"net/http"
	"strings"

	"access-log-analytics/internal/geoip"
	"github.com/gin-gonic/gin"
)

// maxIPLookupBatch bounds one lookup request; the pages ask for what is on screen.
const maxIPLookupBatch = 500

// IPInfo says where an IP is registered and whose network it is.
type IPInfo struct {
	Kind     string `json:"kind"`     // "cn", "overseas", "reserved", "unknown"
	Location string `json:"location"` // e.g. "浙江省 杭州市", "美国 California"
	Owner    string `json:"owner"`    // e.g. "阿里云", "Google", "电信"; "" when no source knows the IP
	Cloud    bool   `json:"cloud"`    // owner is a recognised cloud / CDN / platform
	ASN      uint32 `json:"asn"`      // autonomous system announcing the IP, 0 when unknown
	ASName   string `json:"as_name"`  // its registry description
}

type IPLookupHandler struct {
	geo *geoip.Resolver
}

func NewIPLookupHandler() *IPLookupHandler {
	return &IPLookupHandler{geo: geoip.Default()}
}

// Lookup handles POST /api/v1/ip/lookup. It only consults the offline IP databases,
// so it reads nothing from ClickHouse and sends nothing anywhere.
func (h *IPLookupHandler) Lookup(c *gin.Context) {
	var req struct {
		IPs []string `json:"ips"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数无效"})
		return
	}
	if len(req.IPs) > maxIPLookupBatch {
		req.IPs = req.IPs[:maxIPLookupBatch]
	}
	out := make(map[string]IPInfo, len(req.IPs))
	for _, raw := range req.IPs {
		// A host column may hold a bracketed IPv6 literal.
		ip := strings.Trim(strings.TrimSpace(raw), "[]")
		if _, seen := out[raw]; seen || len(raw) > 64 {
			continue
		}
		loc := h.geo.Lookup(ip)
		out[raw] = IPInfo{Kind: loc.Kind, Location: loc.Label(), Owner: loc.Owner(), Cloud: loc.IsCloud(), ASN: loc.ASN, ASName: loc.ASName}
	}
	c.JSON(http.StatusOK, gin.H{"data": out})
}
