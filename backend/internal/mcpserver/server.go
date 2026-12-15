// Package mcpserver exposes the panel's read-only analytics to AI clients over the
// Model Context Protocol (streamable HTTP). It is a thin layer over the service
// package: every tool maps to queries the web panel already runs.
package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"access-log-analytics/internal/geoip"
	"access-log-analytics/internal/model"
	"access-log-analytics/internal/repository"
	"access-log-analytics/internal/service"
	"access-log-analytics/internal/utils"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	// EndpointPath is where the MCP endpoint is mounted.
	EndpointPath = "/mcp"
	// ClientIPHeader carries the caller's IP from the auth middleware to the tool
	// handlers for the audit log. The middleware always overwrites it.
	ClientIPHeader = "X-Mcp-Client-Ip"
	// AuditUser is the username recorded in the audit log for MCP calls.
	AuditUser = "mcp"

	maxListLimit       = 100
	maxLogPageSize     = 200
	maxTrendBuckets    = 400
	maxUserIPPageSize  = 50
	maxUserIPsPerEntry = 100
)

const instructions = `Access Log Analytics：只读查询 ClickHouse 中的用户访问日志（谁在何时经由哪个节点访问了哪个域名）。
每条日志的字段：time、network、node_id（服务节点）、user_id（用户 UID）、user_ip（客户端 IP）、host（目标域名）、dest_ip、dest_port。
时间范围：所有工具都接受 preset（1h/6h/24h/today/yesterday/3d/7d/30d）或 start_time + end_time；都不传时默认最近 24 小时。
时间一律按 Asia/Shanghai (UTC+8) 解释和返回，每个结果的 time_range 字段说明实际查询的范围。
客户端 IP 的归属地（省、市、运营商）由面板内置的离线 IP 库识别，见 user_ip_locations。
所有工具都是只读的，每次调用都会写入面板的审计日志。`

var toolNames = []string{
	"traffic_overview", "top_hosts", "host_profile", "user_profile", "ip_profile",
	"domain_lookup", "query_logs", "top_nodes", "node_profile", "user_ip_locations",
}

// ToolNames lists the tools the endpoint serves, for display in the settings page.
func ToolNames() []string {
	return append([]string(nil), toolNames...)
}

type tools struct {
	stats   *service.StatsService
	logs    *service.LogService
	userIPs *service.UserIPService
	audit   *repository.AuditRepository
}

// NewHandler builds the MCP HTTP handler. Authentication is the caller's job
// (see middleware.MCPAuthMiddleware); this handler trusts every request it gets.
func NewHandler(stats *service.StatsService, logs *service.LogService, userIPs *service.UserIPService) http.Handler {
	t := &tools{stats: stats, logs: logs, userIPs: userIPs, audit: repository.GetAuditRepo()}
	srv := mcp.NewServer(
		&mcp.Implementation{Name: "access-log-analytics", Title: "Access Log Analytics", Version: "1.0.0"},
		&mcp.ServerOptions{Instructions: instructions},
	)
	t.register(srv)

	return mcp.NewStreamableHTTPHandler(
		func(*http.Request) *mcp.Server { return srv },
		&mcp.StreamableHTTPOptions{
			// Every tool is a single request/response, so no session state is needed.
			Stateless:    true,
			JSONResponse: true,
			// The SDK's DNS-rebinding guard rejects loopback connections whose Host header
			// is not localhost, which is exactly what a same-host nginx reverse proxy sends
			// (deploy/nginx.conf). A rebinding page cannot know the bearer token, so the
			// token check already covers that attack.
			DisableLocalhostProtection: true,
		},
	)
}

func add[In, Out any](srv *mcp.Server, name, title, description string, h mcp.ToolHandlerFor[In, Out]) {
	closedWorld := false
	mcp.AddTool(srv, &mcp.Tool{
		Name:        name,
		Title:       title,
		Description: description,
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closedWorld, Title: title},
	}, h)
}

func (t *tools) register(srv *mcp.Server) {
	add(srv, "traffic_overview", "流量概览",
		"时间范围内的总体指标（请求数、活跃 UID 数、客户端 IP 数、域名数、节点数）和按时间分桶的请求趋势。", t.trafficOverview)
	add(srv, "top_hosts", "域名排行",
		"按请求数排序的域名 Top N，可限定某个节点或某个 UID。", t.topHosts)
	add(srv, "host_profile", "域名画像",
		"单个域名（精确匹配）的总体指标，以及访问它最多的 UID 列表。要匹配子域名请用 domain_lookup。", t.hostProfile)
	add(srv, "user_profile", "用户画像",
		"单个 UID 的总体指标，以及它访问最多的域名列表。", t.userProfile)
	add(srv, "ip_profile", "客户端 IP 画像",
		"单个客户端 IP 的总体指标、使用过该 IP 的 UID 列表，以及该 IP 访问最多的域名。", t.ipProfile)
	add(srv, "domain_lookup", "域名反查用户",
		"查询哪些 UID 访问过某个域名，支持级联子域名、精确、包含三种匹配方式，按请求数排序并分页。", t.domainLookup)
	add(srv, "query_logs", "查询访问日志明细",
		"按条件（AND 组合）筛选原始访问日志，按时间排序并分页，每页最多 200 条。先用统计类工具缩小范围，再用它看明细。", t.queryLogs)
	add(srv, "top_nodes", "节点排行",
		"按请求数排序的服务节点列表，含每个节点的 UID 数和客户端 IP 数。", t.topNodes)
	add(srv, "node_profile", "节点画像",
		"单个服务节点的总体指标。", t.nodeProfile)
	add(srv, "user_ip_locations", "用户 IP 归属与跨省",
		"列出用户用过的客户端 IP 及其归属地（省、市、运营商），并标出跨省用户：IP 落在两个及以上境内省份即为跨省，境外和港澳台 IP 只列出、不计入省份。"+
			"可只看跨省用户、按省份筛选，或用 user_id 查单个用户的全部 IP。归属地是 IP 的注册位置，手机流量的 IP 可能与用户实际所在省份不符，判断时请结合各省的请求占比。", t.userIPLocations)
}

// ---------------------------------------------------------------- shared types

// TimeRange is embedded in every tool input.
type TimeRange struct {
	Preset    string `json:"preset,omitempty" jsonschema:"预设时间范围：1h、6h、24h、today、yesterday、3d、7d、30d。与 start_time/end_time 二选一，都不传时为 24h"`
	StartTime string `json:"start_time,omitempty" jsonschema:"开始时间，UTC+8，格式 YYYY-MM-DD HH:mm:ss，也接受 RFC3339"`
	EndTime   string `json:"end_time,omitempty" jsonschema:"结束时间，UTC+8，格式 YYYY-MM-DD HH:mm:ss，也接受 RFC3339；只传日期时取当天 23:59:59"`
}

// RangeOut echoes the range that was actually queried.
type RangeOut struct {
	Start    string `json:"start"`
	End      string `json:"end"`
	Timezone string `json:"timezone"`
}

func (r TimeRange) resolve() (RangeOut, time.Time, time.Time, error) {
	startUTC, endUTC, err := service.ResolveTimeRange(r.StartTime, r.EndTime, r.Preset)
	if err != nil {
		return RangeOut{}, time.Time{}, time.Time{}, err
	}
	if !startUTC.IsZero() && !endUTC.IsZero() && endUTC.Before(startUTC) {
		return RangeOut{}, time.Time{}, time.Time{}, errors.New("end_time 早于 start_time")
	}
	return RangeOut{
		Start:    utils.FormatToShanghai(startUTC),
		End:      utils.FormatToShanghai(endUTC),
		Timezone: "Asia/Shanghai (UTC+8)",
	}, startUTC, endUTC, nil
}

func (r TimeRange) String() string {
	if r.Preset != "" {
		return "preset=" + r.Preset
	}
	if r.StartTime == "" && r.EndTime == "" {
		return "preset=24h"
	}
	return fmt.Sprintf("start=%s end=%s", r.StartTime, r.EndTime)
}

func clamp(v, def, max int) int {
	if v <= 0 {
		return def
	}
	if v > max {
		return max
	}
	return v
}

// nonNil keeps empty results as [] instead of null in the JSON output.
func nonNil[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

func clientIP(req *mcp.CallToolRequest) string {
	if req == nil || req.Extra == nil {
		return ""
	}
	return req.Extra.Header.Get(ClientIPHeader)
}

// record writes the audit line for tools whose service call does not write one itself.
func (t *tools) record(req *mcp.CallToolRequest, tool, details string, start time.Time) {
	t.audit.Record(AuditUser, clientIP(req), "MCP_QUERY", "Tool: "+tool, details, time.Since(start).Milliseconds())
}

// ---------------------------------------------------------------- traffic_overview

type TrafficOverviewIn struct {
	TimeRange
	Interval string `json:"interval,omitempty" jsonschema:"趋势分桶粒度：5m、15m、1h、1d；不传时按时间范围自动选择"`
}

type TrafficOverviewOut struct {
	TimeRange RangeOut                 `json:"time_range"`
	Overview  *model.DashboardOverview `json:"overview"`
	Trend     []model.TrendPoint       `json:"trend"`
}

var trendIntervals = map[string]time.Duration{
	"5m": 5 * time.Minute, "15m": 15 * time.Minute, "1h": time.Hour, "1d": 24 * time.Hour,
}

func (t *tools) trafficOverview(ctx context.Context, req *mcp.CallToolRequest, in TrafficOverviewIn) (*mcp.CallToolResult, TrafficOverviewOut, error) {
	start := time.Now()
	rng, startUTC, endUTC, err := in.resolve()
	if err != nil {
		return nil, TrafficOverviewOut{}, err
	}
	if in.Interval != "" {
		step, ok := trendIntervals[in.Interval]
		if !ok {
			return nil, TrafficOverviewOut{}, errors.New("interval 只能是 5m、15m、1h、1d")
		}
		if buckets := int(endUTC.Sub(startUTC) / step); buckets > maxTrendBuckets {
			return nil, TrafficOverviewOut{}, fmt.Errorf("该时间范围按 %s 分桶会产生约 %d 个点，请改用更粗的 interval 或缩短时间范围", in.Interval, buckets)
		}
	}
	ov, err := t.stats.GetDashboardOverview(ctx, in.StartTime, in.EndTime, in.Preset)
	if err != nil {
		return nil, TrafficOverviewOut{}, err
	}
	trend, err := t.stats.GetTrend(ctx, in.StartTime, in.EndTime, in.Preset, in.Interval)
	if err != nil {
		return nil, TrafficOverviewOut{}, err
	}
	t.record(req, "traffic_overview", in.TimeRange.String(), start)
	return nil, TrafficOverviewOut{TimeRange: rng, Overview: ov, Trend: nonNil(trend)}, nil
}

// ---------------------------------------------------------------- top_hosts

type TopHostsIn struct {
	TimeRange
	Limit  int    `json:"limit,omitempty" jsonschema:"返回条数，默认 20，最大 100"`
	NodeID *int32 `json:"node_id,omitempty" jsonschema:"只统计该节点"`
	UserID *int64 `json:"user_id,omitempty" jsonschema:"只统计该 UID"`
}

type TopHostsOut struct {
	TimeRange RangeOut             `json:"time_range"`
	Hosts     []model.HostStatItem `json:"hosts"`
}

func (t *tools) topHosts(ctx context.Context, req *mcp.CallToolRequest, in TopHostsIn) (*mcp.CallToolResult, TopHostsOut, error) {
	start := time.Now()
	rng, _, _, err := in.resolve()
	if err != nil {
		return nil, TopHostsOut{}, err
	}
	limit := clamp(in.Limit, 20, maxListLimit)
	hosts, err := t.stats.GetHostRanking(ctx, in.StartTime, in.EndTime, in.Preset, limit, in.NodeID, in.UserID)
	if err != nil {
		return nil, TopHostsOut{}, err
	}
	t.record(req, "top_hosts", fmt.Sprintf("%s limit=%d", in.TimeRange, limit), start)
	return nil, TopHostsOut{TimeRange: rng, Hosts: nonNil(hosts)}, nil
}

// ---------------------------------------------------------------- host_profile

type HostProfileIn struct {
	Host string `json:"host" jsonschema:"域名，精确匹配，例如 www.youtube.com"`
	TimeRange
	UserLimit int `json:"user_limit,omitempty" jsonschema:"返回的 Top UID 条数，默认 20，最大 100"`
}

type HostProfileOut struct {
	TimeRange  RangeOut             `json:"time_range"`
	Overview   *model.HostOverview  `json:"overview"`
	TotalUsers int64                `json:"total_users"`
	TopUsers   []model.HostUserItem `json:"top_users"`
}

func (t *tools) hostProfile(ctx context.Context, req *mcp.CallToolRequest, in HostProfileIn) (*mcp.CallToolResult, HostProfileOut, error) {
	rng, _, _, err := in.resolve()
	if err != nil {
		return nil, HostProfileOut{}, err
	}
	if strings.TrimSpace(in.Host) == "" {
		return nil, HostProfileOut{}, errors.New("host 不能为空")
	}
	ov, err := t.stats.GetHostOverview(ctx, in.Host, in.StartTime, in.EndTime, in.Preset, AuditUser, clientIP(req))
	if err != nil {
		return nil, HostProfileOut{}, err
	}
	total, users, err := t.stats.GetHostUsers(ctx, in.Host, in.StartTime, in.EndTime, in.Preset, "requests", "desc", 1, clamp(in.UserLimit, 20, maxListLimit))
	if err != nil {
		return nil, HostProfileOut{}, err
	}
	return nil, HostProfileOut{TimeRange: rng, Overview: ov, TotalUsers: total, TopUsers: nonNil(users)}, nil
}

// ---------------------------------------------------------------- user_profile

type UserProfileIn struct {
	UserID int64 `json:"user_id" jsonschema:"用户 UID"`
	TimeRange
	HostLimit int `json:"host_limit,omitempty" jsonschema:"返回的 Top 域名条数，默认 20，最大 100"`
}

type UserProfileOut struct {
	TimeRange RangeOut             `json:"time_range"`
	Overview  *model.UserOverview  `json:"overview"`
	TopHosts  []model.UserHostItem `json:"top_hosts"`
}

func (t *tools) userProfile(ctx context.Context, req *mcp.CallToolRequest, in UserProfileIn) (*mcp.CallToolResult, UserProfileOut, error) {
	rng, _, _, err := in.resolve()
	if err != nil {
		return nil, UserProfileOut{}, err
	}
	ov, err := t.stats.GetUserOverview(ctx, in.UserID, in.StartTime, in.EndTime, in.Preset, AuditUser, clientIP(req))
	if err != nil {
		return nil, UserProfileOut{}, err
	}
	hosts, err := t.stats.GetUserTopHosts(ctx, in.UserID, in.StartTime, in.EndTime, in.Preset, clamp(in.HostLimit, 20, maxListLimit))
	if err != nil {
		return nil, UserProfileOut{}, err
	}
	return nil, UserProfileOut{TimeRange: rng, Overview: ov, TopHosts: nonNil(hosts)}, nil
}

// ---------------------------------------------------------------- ip_profile

type IPProfileIn struct {
	IP string `json:"ip" jsonschema:"客户端 IP，IPv4 或 IPv6，精确匹配"`
	TimeRange
	Limit int `json:"limit,omitempty" jsonschema:"UID 列表和域名列表各自的返回条数，默认 20，最大 100"`
}

type IPProfileOut struct {
	TimeRange RangeOut             `json:"time_range"`
	Overview  *model.IPOverview    `json:"overview"`
	Users     []model.IPUserItem   `json:"users"`
	TopHosts  []model.UserHostItem `json:"top_hosts"`
}

func (t *tools) ipProfile(ctx context.Context, req *mcp.CallToolRequest, in IPProfileIn) (*mcp.CallToolResult, IPProfileOut, error) {
	rng, _, _, err := in.resolve()
	if err != nil {
		return nil, IPProfileOut{}, err
	}
	if strings.TrimSpace(in.IP) == "" {
		return nil, IPProfileOut{}, errors.New("ip 不能为空")
	}
	limit := clamp(in.Limit, 20, maxListLimit)
	ov, err := t.stats.GetIPOverview(ctx, in.IP, in.StartTime, in.EndTime, in.Preset, AuditUser, clientIP(req))
	if err != nil {
		return nil, IPProfileOut{}, err
	}
	users, err := t.stats.GetIPUsers(ctx, in.IP, in.StartTime, in.EndTime, in.Preset, limit)
	if err != nil {
		return nil, IPProfileOut{}, err
	}
	hosts, err := t.stats.GetIPTopHosts(ctx, in.IP, in.StartTime, in.EndTime, in.Preset, limit)
	if err != nil {
		return nil, IPProfileOut{}, err
	}
	return nil, IPProfileOut{TimeRange: rng, Overview: ov, Users: nonNil(users), TopHosts: nonNil(hosts)}, nil
}

// ---------------------------------------------------------------- domain_lookup

type DomainLookupIn struct {
	Domain string `json:"domain" jsonschema:"域名，例如 youtube.com"`
	Mode   string `json:"mode,omitempty" jsonschema:"匹配方式：subdomain（默认，域名本身及其所有子域名）、exact（精确）、contains（包含该字符串）"`
	TimeRange
	Page     int `json:"page,omitempty" jsonschema:"页码，从 1 开始"`
	PageSize int `json:"page_size,omitempty" jsonschema:"每页条数，默认 50，最大 100"`
}

type DomainLookupOut struct {
	TimeRange  RangeOut                 `json:"time_range"`
	Mode       string                   `json:"mode"`
	TotalUsers int64                    `json:"total_users"`
	Page       int                      `json:"page"`
	PageSize   int                      `json:"page_size"`
	Users      []model.DomainLookupItem `json:"users"`
}

func (t *tools) domainLookup(ctx context.Context, req *mcp.CallToolRequest, in DomainLookupIn) (*mcp.CallToolResult, DomainLookupOut, error) {
	rng, _, _, err := in.resolve()
	if err != nil {
		return nil, DomainLookupOut{}, err
	}
	if strings.TrimSpace(in.Domain) == "" {
		return nil, DomainLookupOut{}, errors.New("domain 不能为空")
	}
	mode := in.Mode
	switch mode {
	case "":
		mode = "subdomain"
	case "subdomain", "exact", "contains":
	default:
		return nil, DomainLookupOut{}, errors.New("mode 只能是 subdomain、exact、contains")
	}
	page, pageSize := clamp(in.Page, 1, 1<<30), clamp(in.PageSize, 50, maxListLimit)
	total, users, err := t.stats.DomainLookup(ctx, in.Domain, mode, in.StartTime, in.EndTime, in.Preset, AuditUser, clientIP(req), page, pageSize)
	if err != nil {
		return nil, DomainLookupOut{}, err
	}
	return nil, DomainLookupOut{TimeRange: rng, Mode: mode, TotalUsers: total, Page: page, PageSize: pageSize, Users: nonNil(users)}, nil
}

// ---------------------------------------------------------------- query_logs

type QueryLogsIn struct {
	TimeRange
	UserID    *int64  `json:"user_id,omitempty" jsonschema:"用户 UID"`
	UserIP    string  `json:"user_ip,omitempty" jsonschema:"客户端 IP，精确匹配"`
	Host      string  `json:"host,omitempty" jsonschema:"目标域名"`
	HostMatch string  `json:"host_match,omitempty" jsonschema:"host 的匹配方式：contains（默认）、subdomain、exact"`
	NodeID    *int32  `json:"node_id,omitempty" jsonschema:"服务节点 ID"`
	Network   string  `json:"network,omitempty" jsonschema:"网络类型，例如 tcp、udp"`
	DestIP    string  `json:"dest_ip,omitempty" jsonschema:"目标 IP，精确匹配"`
	DestPort  *uint16 `json:"dest_port,omitempty" jsonschema:"目标端口"`
	Order     string  `json:"order,omitempty" jsonschema:"按时间排序：desc（默认，最新在前）或 asc"`
	Page      int     `json:"page,omitempty" jsonschema:"页码，从 1 开始"`
	PageSize  int     `json:"page_size,omitempty" jsonschema:"每页条数，默认 50，最大 200"`
}

// LogRow is model.AccessLog without the redundant time encodings.
type LogRow struct {
	Time     string `json:"time" jsonschema:"访问时间，UTC+8"`
	TimeUTC  string `json:"time_utc"`
	Network  string `json:"network"`
	NodeID   int32  `json:"node_id"`
	UserID   int64  `json:"user_id"`
	UserIP   string `json:"user_ip"`
	Host     string `json:"host"`
	DestIP   string `json:"dest_ip"`
	DestPort uint16 `json:"dest_port"`
}

type QueryLogsOut struct {
	TimeRange RangeOut `json:"time_range"`
	Total     int64    `json:"total" jsonschema:"符合条件的日志总条数"`
	Page      int      `json:"page"`
	PageSize  int      `json:"page_size"`
	Logs      []LogRow `json:"logs"`
}

func (t *tools) queryLogs(ctx context.Context, req *mcp.CallToolRequest, in QueryLogsIn) (*mcp.CallToolResult, QueryLogsOut, error) {
	rng, _, _, err := in.resolve()
	if err != nil {
		return nil, QueryLogsOut{}, err
	}
	switch in.HostMatch {
	case "", "contains", "subdomain", "exact":
	default:
		return nil, QueryLogsOut{}, errors.New("host_match 只能是 contains、subdomain、exact")
	}
	switch in.Order {
	case "", "desc", "asc":
	default:
		return nil, QueryLogsOut{}, errors.New("order 只能是 desc 或 asc")
	}
	q := model.LogQueryRequest{
		StartTime: in.StartTime, EndTime: in.EndTime, Preset: in.Preset,
		UserID: in.UserID, UserIP: in.UserIP, Host: in.Host, HostMatch: in.HostMatch,
		NodeID: in.NodeID, Network: in.Network, DestIP: in.DestIP, DestPort: in.DestPort,
		Order:    in.Order,
		Page:     clamp(in.Page, 1, 1<<30),
		PageSize: clamp(in.PageSize, 50, maxLogPageSize),
	}
	resp, err := t.logs.QueryLogs(ctx, q, AuditUser, clientIP(req))
	if err != nil {
		return nil, QueryLogsOut{}, err
	}
	rows := make([]LogRow, 0, len(resp.Data))
	for _, l := range resp.Data {
		rows = append(rows, LogRow{
			Time: l.TimeLocal, TimeUTC: l.TimeUTC, Network: l.Network, NodeID: l.NodeID,
			UserID: l.UserID, UserIP: l.UserIP, Host: l.Host, DestIP: l.DestIP, DestPort: l.DestPort,
		})
	}
	return nil, QueryLogsOut{TimeRange: rng, Total: resp.Total, Page: q.Page, PageSize: q.PageSize, Logs: rows}, nil
}

// ---------------------------------------------------------------- top_nodes / node_profile

type TopNodesIn struct {
	TimeRange
	Limit int `json:"limit,omitempty" jsonschema:"返回条数，默认 50，最大 100"`
}

type TopNodesOut struct {
	TimeRange RangeOut             `json:"time_range"`
	Nodes     []model.NodeStatItem `json:"nodes"`
}

func (t *tools) topNodes(ctx context.Context, req *mcp.CallToolRequest, in TopNodesIn) (*mcp.CallToolResult, TopNodesOut, error) {
	start := time.Now()
	rng, _, _, err := in.resolve()
	if err != nil {
		return nil, TopNodesOut{}, err
	}
	limit := clamp(in.Limit, 50, maxListLimit)
	nodes, err := t.stats.GetNodeRanking(ctx, in.StartTime, in.EndTime, in.Preset, limit)
	if err != nil {
		return nil, TopNodesOut{}, err
	}
	t.record(req, "top_nodes", fmt.Sprintf("%s limit=%d", in.TimeRange, limit), start)
	return nil, TopNodesOut{TimeRange: rng, Nodes: nonNil(nodes)}, nil
}

type NodeProfileIn struct {
	NodeID int32 `json:"node_id" jsonschema:"服务节点 ID"`
	TimeRange
}

type NodeProfileOut struct {
	TimeRange RangeOut            `json:"time_range"`
	Overview  *model.NodeOverview `json:"overview"`
}

func (t *tools) nodeProfile(ctx context.Context, req *mcp.CallToolRequest, in NodeProfileIn) (*mcp.CallToolResult, NodeProfileOut, error) {
	start := time.Now()
	rng, _, _, err := in.resolve()
	if err != nil {
		return nil, NodeProfileOut{}, err
	}
	ov, err := t.stats.GetNodeOverview(ctx, in.NodeID, in.StartTime, in.EndTime, in.Preset)
	if err != nil {
		return nil, NodeProfileOut{}, err
	}
	t.record(req, "node_profile", fmt.Sprintf("node_id=%d %s", in.NodeID, in.TimeRange), start)
	return nil, NodeProfileOut{TimeRange: rng, Overview: ov}, nil
}

// ---------------------------------------------------------------- user_ip_locations

type UserIPLocationsIn struct {
	TimeRange
	CrossOnly     bool   `json:"cross_only,omitempty" jsonschema:"只返回跨省用户"`
	ConfirmedOnly bool   `json:"confirmed_only,omitempty" jsonschema:"只返回两个 IP 库都确认跨省的用户（需要面板加载了第二个 IP 库）"`
	UserID        *int64 `json:"user_id,omitempty" jsonschema:"只查这个 UID"`
	Province      string `json:"province,omitempty" jsonschema:"只返回在该省份出现过的用户，例如 广东、北京、新疆"`
	SortBy        string `json:"sort_by,omitempty" jsonschema:"排序：provinces（默认，省份数多的在前）、ips、requests、last_seen"`
	Page          int    `json:"page,omitempty" jsonschema:"页码，从 1 开始"`
	PageSize      int    `json:"page_size,omitempty" jsonschema:"每页用户数，默认 20，最大 50"`
	IPsPerUser    int    `json:"ips_per_user,omitempty" jsonschema:"每个用户最多列出多少个 IP（按请求数从多到少），默认 10，最大 100；ip_count 始终是真实总数"`
}

type UserProvinceOut struct {
	Province string `json:"province"`
	IPs      int    `json:"ips" jsonschema:"该用户在这个省份用过的 IP 数"`
	Requests int64  `json:"requests"`
}

type UserIPOut struct {
	IP          string `json:"ip"`
	Kind        string `json:"kind" jsonschema:"归属类型：cn 为境内省份，overseas 为境外或港澳台，reserved 为内网或保留地址，unknown 为无法识别"`
	Province    string `json:"province" jsonschema:"境内省份；其他情况为空"`
	ProvinceAlt string `json:"province_alt" jsonschema:"第二个 IP 库给出的省份，没有则为空"`
	Check       string `json:"check" jsonschema:"两库比对结果：confirmed 为一致，conflict 为不一致，unverified 为第二库无有效结论；未加载第二库时为空"`
	Location    string `json:"location" jsonschema:"归属地全称，例如 广东省 深圳市"`
	ISP         string `json:"isp"`
	Requests    int64  `json:"requests"`
	FirstSeen   string `json:"first_seen"`
	LastSeen    string `json:"last_seen"`
}

type UserIPUserOut struct {
	UserID         int64             `json:"user_id"`
	CrossProvince  bool              `json:"cross_province"`
	CrossConfirmed bool              `json:"cross_confirmed" jsonschema:"只统计两库一致的 IP 时是否仍然跨省；未加载第二库时恒为 false"`
	Requests       int64             `json:"requests"`
	IPCount        int               `json:"ip_count"`
	Provinces      []UserProvinceOut `json:"provinces" jsonschema:"按请求数从多到少"`
	IPs            []UserIPOut       `json:"ips"`
	LastSeen       string            `json:"last_seen"`
}

type UserIPLocationsOut struct {
	TimeRange           RangeOut        `json:"time_range"`
	TotalUsers          int             `json:"total_users" jsonschema:"时间范围内的全部用户数"`
	CrossUsers          int             `json:"cross_users" jsonschema:"其中的跨省用户数"`
	CrossConfirmedUsers int             `json:"cross_confirmed_users" jsonschema:"其中两个 IP 库都确认跨省的用户数"`
	SecondDatabase      string          `json:"second_database" jsonschema:"用于交叉比对的第二个 IP 库名称，未加载时为空（此时 check、cross_confirmed 无意义）"`
	MatchedUsers        int             `json:"matched_users" jsonschema:"符合本次筛选条件的用户数"`
	Page                int             `json:"page"`
	PageSize            int             `json:"page_size"`
	Users               []UserIPUserOut `json:"users"`
	UnlocatedIPv6       int             `json:"unlocated_ipv6" jsonschema:"因未加载 IPv6 归属地库而无法识别的 IPv6 地址数，这些地址不参与跨省判定"`
	Truncated           bool            `json:"truncated" jsonschema:"为 true 表示用户与 IP 的组合超过统计上限，结果不完整，应缩短时间范围"`
}

var userIPSortKeys = map[string]string{"": "regions", "provinces": "regions", "ips": "ips", "requests": "requests", "last_seen": "last_seen"}

func (t *tools) userIPLocations(ctx context.Context, req *mcp.CallToolRequest, in UserIPLocationsIn) (*mcp.CallToolResult, UserIPLocationsOut, error) {
	rng, _, _, err := in.resolve()
	if err != nil {
		return nil, UserIPLocationsOut{}, err
	}
	sortBy, ok := userIPSortKeys[in.SortBy]
	if !ok {
		return nil, UserIPLocationsOut{}, errors.New("sort_by 只能是 provinces、ips、requests、last_seen")
	}
	resp, err := t.userIPs.Query(ctx, service.UserIPQuery{
		StartTime: in.StartTime, EndTime: in.EndTime, Preset: in.Preset,
		CrossOnly:     in.CrossOnly,
		ConfirmedOnly: in.ConfirmedOnly,
		UserID:        in.UserID,
		// Accept the full name too: 广东省 and 广东 are the same filter.
		Region:   geoip.ShortProvince(strings.TrimSpace(in.Province)),
		SortBy:   sortBy,
		Page:     clamp(in.Page, 1, 1<<30),
		PageSize: clamp(in.PageSize, 20, maxUserIPPageSize),
	}, AuditUser, clientIP(req))
	if err != nil {
		return nil, UserIPLocationsOut{}, err
	}
	return nil, userIPLocationsOut(rng, resp, clamp(in.IPsPerUser, 10, maxUserIPsPerEntry)), nil
}

// userIPLocationsOut reshapes the page for AI clients: provinces instead of the
// internal "region" naming, and a bounded IP list per user.
func userIPLocationsOut(rng RangeOut, resp *model.UserIPResponse, ipsPerUser int) UserIPLocationsOut {
	out := UserIPLocationsOut{
		TimeRange: rng, TotalUsers: resp.TotalUsers, CrossUsers: resp.CrossUsers, MatchedUsers: resp.Total,
		CrossConfirmedUsers: resp.CrossConfirmedUsers, SecondDatabase: resp.IPDatabase.AltName,
		Page: resp.Page, PageSize: resp.PageSize, UnlocatedIPv6: resp.UnlocatedIPv6, Truncated: resp.Truncated,
		Users: make([]UserIPUserOut, 0, len(resp.Data)),
	}
	for _, u := range resp.Data {
		user := UserIPUserOut{
			UserID: u.UserID, CrossProvince: u.CrossProvince, CrossConfirmed: u.CrossConfirmed, Requests: u.Requests, IPCount: u.IPCount, LastSeen: u.LastSeen,
			Provinces: make([]UserProvinceOut, 0, len(u.Regions)),
			IPs:       make([]UserIPOut, 0, min(len(u.IPs), ipsPerUser)),
		}
		for _, r := range u.Regions {
			user.Provinces = append(user.Provinces, UserProvinceOut{Province: r.Region, IPs: r.IPs, Requests: r.Requests})
		}
		for _, ip := range u.IPs[:min(len(u.IPs), ipsPerUser)] {
			user.IPs = append(user.IPs, UserIPOut{
				IP: ip.IP, Kind: ip.Kind, Province: ip.Region, ProvinceAlt: ip.AltRegion, Check: ip.Check, Location: ip.Location, ISP: ip.ISP,
				Requests: ip.Requests, FirstSeen: ip.FirstSeen, LastSeen: ip.LastSeen,
			})
		}
		out.Users = append(out.Users, user)
	}
	return out
}
