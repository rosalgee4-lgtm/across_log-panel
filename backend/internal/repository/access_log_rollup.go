package repository

import (
	"context"
	"fmt"
	"time"

	"access-log-analytics/internal/model"
	"access-log-analytics/internal/rollup"
	"access-log-analytics/internal/utils"
	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"
)

// Hybrid queries: whole hours come from the rollup tables, the partial hours at both
// ends of the range (and recent hours not rolled up yet) come from the raw log, and
// the two are merged. Request counts are exact sums. Distinct users and IPs travel as
// HyperLogLog sketches, so those two figures are estimates (see package rollup).
//
// Outer column aliases deliberately differ from the inner column names: with the same
// name ClickHouse resolves the alias inside the aggregate and rejects the query.

// rawEdges selects the parts of the range the rollup does not cover.
const rawEdges = "((time >= ? AND time < ?) OR (time >= ? AND time <= ?))"

func edgeArgs(p rollup.Plan) []interface{} {
	return []interface{}{p.Start, p.MidStart, p.MidEnd, p.End}
}

func midArgs(p rollup.Plan) []interface{} {
	return []interface{}{p.MidStart, p.MidEnd}
}

func concat(parts ...[]interface{}) []interface{} {
	var out []interface{}
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

// nodeSource yields per-(hour, node) partial aggregates for the whole range.
var nodeSource = `
	SELECT bucket, node_id, requests, users, ips
	FROM ` + rollup.NodeTable + `
	WHERE bucket >= ? AND bucket < ?
	UNION ALL
	SELECT toStartOfHour(toDateTime(time)) AS bucket, ` + rollup.NodeExpr + ` AS node_id, count() AS requests,
	       ` + rollup.NodeUsersState + ` AS users, ` + rollup.NodeIPsState + ` AS ips
	FROM ` + rollup.RawTable + `
	WHERE ` + rawEdges + `
	GROUP BY bucket, node_id`

func (r *AccessLogRepository) overviewFromRollup(ctx context.Context, conn driver.Conn, p rollup.Plan) (model.DashboardOverview, error) {
	var requests, users, ips, nodes, hosts uint64
	err := conn.QueryRow(ctx, `
		SELECT sum(requests), `+rollup.NodeMerge+`(users), `+rollup.NodeMerge+`(ips), uniqExact(node_id)
		FROM (`+nodeSource+`)`, concat(midArgs(p), edgeArgs(p))...).Scan(&requests, &users, &ips, &nodes)
	if err != nil {
		return model.DashboardOverview{}, err
	}
	// The same estimator over the same set of hosts as the raw query, so the same value.
	err = conn.QueryRow(ctx, `
		SELECT uniqCombined64(host)
		FROM (
			SELECT host FROM `+rollup.HostTable+` WHERE bucket >= ? AND bucket < ?
			UNION ALL
			SELECT toString(host) AS host FROM `+rollup.RawTable+` WHERE `+rawEdges+`
		)`, concat(midArgs(p), edgeArgs(p))...).Scan(&hosts)
	if err != nil {
		return model.DashboardOverview{}, err
	}
	return model.DashboardOverview{
		TotalRequests: int64(requests), ActiveUsers: int64(users), UniqueIPs: int64(ips),
		TotalHosts: int64(hosts), TotalNodes: int64(nodes),
	}, nil
}

// trendFromRollup serves hour and day buckets; finer buckets need the raw log.
func (r *AccessLogRepository) trendFromRollup(ctx context.Context, conn driver.Conn, p rollup.Plan, ckInterval string) ([]model.TrendPoint, error) {
	rows, err := conn.Query(ctx, fmt.Sprintf(`
		SELECT toStartOfInterval(bucket, %s) AS slot, sum(requests) AS request_total, `+rollup.NodeMerge+`(users) AS user_total
		FROM (`+nodeSource+`)
		GROUP BY slot
		ORDER BY slot ASC`, ckInterval), concat(midArgs(p), edgeArgs(p))...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var points []model.TrendPoint
	for rows.Next() {
		var slot time.Time
		var requests, users uint64
		if err := rows.Scan(&slot, &requests, &users); err != nil {
			return nil, err
		}
		points = append(points, model.TrendPoint{
			BucketLocal: utils.FormatToShanghai(slot), BucketUTC: utils.FormatISO8601(slot),
			Requests: int64(requests), Users: int64(users),
		})
	}
	return points, rows.Err()
}

func (r *AccessLogRepository) hostRankingFromRollup(ctx context.Context, conn driver.Conn, p rollup.Plan, limit int) ([]model.HostStatItem, error) {
	// As in the raw query: pick the top hosts by request count first, then merge the
	// distinct-count sketches for those hosts only.
	query := `
		WITH top AS (
			SELECT host
			FROM (
				SELECT host, requests FROM ` + rollup.HostTable + ` WHERE bucket >= ? AND bucket < ?
				UNION ALL
				SELECT toString(host) AS host, count() AS requests FROM ` + rollup.RawTable + ` WHERE ` + rawEdges + ` GROUP BY host
			)
			GROUP BY host
			ORDER BY sum(requests) DESC, host ASC
			LIMIT ?
		)
		SELECT host, sum(requests) AS request_total, ` + rollup.HostMerge + `(users) AS user_total,
		       ` + rollup.HostMerge + `(ips) AS ip_total, max(last_seen) AS seen
		FROM (
			SELECT host, requests, users, ips, last_seen
			FROM ` + rollup.HostTable + `
			WHERE bucket >= ? AND bucket < ? AND host IN (SELECT host FROM top)
			UNION ALL
			SELECT toString(host) AS host, count() AS requests, ` + rollup.HostUsersState + ` AS users,
			       ` + rollup.HostIPsState + ` AS ips, toDateTime(max(time)) AS last_seen
			FROM ` + rollup.RawTable + `
			WHERE ` + rawEdges + ` AND host IN (SELECT host FROM top)
			GROUP BY host
		)
		GROUP BY host
		ORDER BY request_total DESC, host ASC
		LIMIT ?`
	args := concat(midArgs(p), edgeArgs(p), []interface{}{limit}, midArgs(p), edgeArgs(p), []interface{}{limit})
	rows, err := conn.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var list []model.HostStatItem
	for rows.Next() {
		var item model.HostStatItem
		var requests, users, ips uint64
		var lastSeen time.Time
		if err := rows.Scan(&item.Host, &requests, &users, &ips, &lastSeen); err != nil {
			return nil, err
		}
		item.Rank = len(list) + 1
		item.Requests, item.Users, item.IPs = int64(requests), int64(users), int64(ips)
		item.LastSeen = utils.FormatToShanghai(lastSeen)
		list = append(list, item)
	}
	return list, rows.Err()
}

func (r *AccessLogRepository) nodeRankingFromRollup(ctx context.Context, conn driver.Conn, p rollup.Plan, limit int) ([]model.NodeStatItem, error) {
	rows, err := conn.Query(ctx, `
		SELECT node_id, sum(requests) AS request_total, `+rollup.NodeMerge+`(users) AS user_total, `+rollup.NodeMerge+`(ips) AS ip_total
		FROM (`+nodeSource+`)
		GROUP BY node_id
		ORDER BY request_total DESC, node_id ASC
		LIMIT ?`, concat(midArgs(p), edgeArgs(p), []interface{}{limit})...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var list []model.NodeStatItem
	for rows.Next() {
		var item model.NodeStatItem
		var requests, users, ips uint64
		if err := rows.Scan(&item.NodeID, &requests, &users, &ips); err != nil {
			return nil, err
		}
		item.Requests, item.Users, item.IPs = int64(requests), int64(users), int64(ips)
		list = append(list, item)
	}
	return list, rows.Err()
}
