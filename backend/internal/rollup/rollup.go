// Package rollup keeps an hourly pre-aggregation of default.access_log in ClickHouse
// so that long time ranges do not have to scan the raw log.
//
// How it works
//
//   - Once an hour has ended (plus a grace period for late rows) the panel aggregates
//     that hour of raw log into two small tables: one row per (hour, host) and one row
//     per (hour, node). Each hour is written exactly once and then marked as done.
//   - A query uses the rollup for the whole hours it has, and the raw log for the rest:
//     the partial hours at both ends of the range and any recent hour not rolled up yet.
//
// # What is exact and what is estimated
//
// Request counts are plain sums, so they are exact, and so is every ranking by
// requests. Distinct users and distinct IPs are kept as HyperLogLog sketches
// (uniqCombined64) of a fixed, small size. Keeping the exact sets instead was tried
// and rejected: a set holds every user and IP seen in the hour, which made the rollup
// as large as the raw log. The price is that distinct counts served from the rollup
// are estimates: measured within 1% for the overview, the trend and per-node figures,
// and within 4% (typically about 1%) for per-host figures.
//
// It deliberately does not use a materialized view. A view runs inside every INSERT
// into access_log, so a failing view would fail log ingestion; here the only writer
// is this package, and nothing touches the raw table or its writers.
//
// The feature is off until an administrator enables it, because it creates tables and
// runs INSERT ... SELECT in the configured ClickHouse.
package rollup

import (
	"context"
	"fmt"
	"log"
	"sort"
	"strings"
	"sync"
	"time"

	"access-log-analytics/internal/config"
	"access-log-analytics/internal/database"
	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"
)

const (
	RawTable   = "default.access_log"
	HostTable  = "default.access_log_rollup_host"
	NodeTable  = "default.access_log_rollup_node"
	StateTable = "default.access_log_rollup_state"

	// Raw columns are normalised so the sketch types do not depend on the raw table's
	// exact column types.
	UserExpr = "toInt64(user_id)"
	IPExpr   = "toString(user_ip)"
	NodeExpr = "toInt32(node_id)"

	// HyperLogLog precision p means 2^p registers. Larger is more accurate and bigger.
	// Measured with uniqCombined64 on ClickHouse 26.11, largest error over five data
	// sets for cardinalities from 2,000 to 2,000,000, and the size of one full sketch:
	//
	//	p=12  5.8%   3 KB        p=16  0.9%   49 KB
	//	p=14  3.6%  12 KB        p=17  0.5%   98 KB
	//
	// The node table has few rows and feeds the headline numbers and the trend, so it
	// gets the finer sketch. The host table has a row per host per hour.
	nodePrecision = 16
	hostPrecision = 14

	// grace is how long after an hour has ended the panel waits before aggregating it.
	grace = 10 * time.Minute
	// MinFullHours is the least number of rolled-up hours that makes the rollup worth using.
	MinFullHours = 3
	// maxRawTail bounds how much recent raw log a hybrid query may still have to scan.
	maxRawTail = 4 * time.Hour
	// hoursPerRun bounds one pass of the worker so that status and settings stay responsive.
	hoursPerRun = 24
	// hostShards is how many slices an hour's hosts are split into when aggregating
	// them in one statement does not fit in the query memory limit.
	hostShards   = 16
	idleInterval = time.Minute
)

// Aggregate function names for the two tables. The writer and the raw-log side of a
// hybrid query must build states of exactly the type the tables store.
var (
	NodeUsersState = fmt.Sprintf("uniqCombined64State(%d)(%s)", nodePrecision, UserExpr)
	NodeIPsState   = fmt.Sprintf("uniqCombined64State(%d)(%s)", nodePrecision, IPExpr)
	NodeMerge      = fmt.Sprintf("uniqCombined64Merge(%d)", nodePrecision)
	HostUsersState = fmt.Sprintf("uniqCombined64State(%d)(%s)", hostPrecision, UserExpr)
	HostIPsState   = fmt.Sprintf("uniqCombined64State(%d)(%s)", hostPrecision, IPExpr)
	HostMerge      = fmt.Sprintf("uniqCombined64Merge(%d)", hostPrecision)
)

var ddl = []string{
	`CREATE TABLE IF NOT EXISTS ` + HostTable + ` (
		bucket    DateTime,
		host      String,
		requests  UInt64,
		users     AggregateFunction(uniqCombined64(` + fmt.Sprint(hostPrecision) + `), Int64),
		ips       AggregateFunction(uniqCombined64(` + fmt.Sprint(hostPrecision) + `), String),
		last_seen DateTime
	) ENGINE = MergeTree PARTITION BY toYYYYMM(bucket) ORDER BY (bucket, host)`,
	`CREATE TABLE IF NOT EXISTS ` + NodeTable + ` (
		bucket   DateTime,
		node_id  Int32,
		requests UInt64,
		users    AggregateFunction(uniqCombined64(` + fmt.Sprint(nodePrecision) + `), Int64),
		ips      AggregateFunction(uniqCombined64(` + fmt.Sprint(nodePrecision) + `), String)
	) ENGINE = MergeTree PARTITION BY toYYYYMM(bucket) ORDER BY (bucket, node_id)`,
	`CREATE TABLE IF NOT EXISTS ` + StateTable + ` (
		bucket      DateTime,
		finished_at DateTime
	) ENGINE = MergeTree ORDER BY bucket`,
}

// Manager builds the rollup in the background and tells queries which hours it covers.
type Manager struct {
	db  *database.ClickHouseManager
	now func() time.Time

	mu          sync.RWMutex
	done        map[int64]struct{} // completed hours, as unix seconds of the hour start
	loaded      bool               // done was read from ClickHouse
	tablesReady bool
	tzAligned   bool      // the server's UTC offset is a whole number of hours
	earliest    time.Time // oldest row in the raw log
	earliestAt  time.Time
	lastError   string
	lastRunAt   time.Time
	working     bool

	wake chan struct{}

	// extraSettings are added to the worker's statements; tests use it to impose limits.
	extraSettings clickhouse.Settings
}

var (
	defaultManager *Manager
	defaultOnce    sync.Once
)

// Default returns the process-wide manager.
func Default() *Manager {
	defaultOnce.Do(func() { defaultManager = New(database.GetCKManager()) })
	return defaultManager
}

// New creates a manager that is not started; tests drive it with RunOnce.
func New(db *database.ClickHouseManager) *Manager {
	return &Manager{db: db, now: time.Now, done: make(map[int64]struct{}), wake: make(chan struct{}, 1)}
}

// Start runs the background worker until ctx is cancelled.
func (m *Manager) Start(ctx context.Context) {
	go func() {
		for {
			more := false
			if config.GetRollupConfig().Enabled {
				more = m.RunOnce(ctx)
			}
			wait := idleInterval
			if more {
				wait = 200 * time.Millisecond // keep backfilling, but leave room for other queries
			}
			select {
			case <-ctx.Done():
				return
			case <-m.wake:
			case <-time.After(wait):
			}
		}
	}()
}

// Wake makes the worker look at the settings again right away.
func (m *Manager) Wake() {
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

func hourFloor(t time.Time) time.Time { return t.UTC().Truncate(time.Hour) }

func hourCeil(t time.Time) time.Time {
	f := hourFloor(t)
	if f.Equal(t.UTC()) {
		return f
	}
	return f.Add(time.Hour)
}

// longQuery lifts the connection's 60 second limit for the worker's own statements.
func (m *Manager) longQuery(ctx context.Context) context.Context {
	settings := clickhouse.Settings{"max_execution_time": 900}
	for k, v := range m.extraSettings {
		settings[k] = v
	}
	return clickhouse.Context(ctx, clickhouse.WithSettings(settings))
}

func isMemoryLimit(err error) bool {
	return err != nil && (strings.Contains(err.Error(), "MEMORY_LIMIT_EXCEEDED") || strings.Contains(err.Error(), "code: 241"))
}

func (m *Manager) fail(step string, err error) bool {
	m.mu.Lock()
	m.lastError = fmt.Sprintf("%s: %v", step, err)
	// Whatever went wrong, do not trust cached knowledge about the database.
	m.loaded, m.tablesReady = false, false
	m.mu.Unlock()
	log.Printf("[预聚合] %s 失败: %v", step, err)
	return false
}

// prepare creates the tables and loads what is already rolled up.
func (m *Manager) prepare(ctx context.Context, conn driver.Conn) error {
	m.mu.RLock()
	ready, loaded := m.tablesReady, m.loaded
	m.mu.RUnlock()

	if !ready {
		for _, stmt := range ddl {
			if err := conn.Exec(ctx, stmt); err != nil {
				return fmt.Errorf("建表: %w", err)
			}
		}
		// Hour buckets are UTC hours. Day and hour grouping in queries follows the
		// server's time zone, which only lines up when its offset is whole hours.
		var offset int32
		if err := conn.QueryRow(ctx, "SELECT toInt32(timezoneOffset(now()))").Scan(&offset); err != nil {
			return fmt.Errorf("读取服务器时区: %w", err)
		}
		m.mu.Lock()
		m.tablesReady, m.tzAligned = true, offset%3600 == 0
		m.mu.Unlock()
	}
	if !loaded {
		rows, err := conn.Query(ctx, "SELECT DISTINCT toUnixTimestamp(bucket) FROM "+StateTable)
		if err != nil {
			return fmt.Errorf("读取进度: %w", err)
		}
		defer rows.Close()
		done := make(map[int64]struct{})
		for rows.Next() {
			var ts uint32
			if err := rows.Scan(&ts); err != nil {
				return fmt.Errorf("读取进度: %w", err)
			}
			done[int64(ts)] = struct{}{}
		}
		if err := rows.Err(); err != nil {
			return fmt.Errorf("读取进度: %w", err)
		}
		m.mu.Lock()
		m.done, m.loaded = done, true
		m.mu.Unlock()
	}
	return nil
}

// window returns the hours the rollup should hold right now: [from, to).
func (m *Manager) window(ctx context.Context, conn driver.Conn, days int) (from, to time.Time, err error) {
	now := m.now()
	to = hourFloor(now.Add(-grace)) // the hour starting here is not finished (or still in its grace period)
	from = hourFloor(now.Add(-time.Duration(days) * 24 * time.Hour))

	m.mu.RLock()
	earliest, at := m.earliest, m.earliestAt
	m.mu.RUnlock()
	if now.Sub(at) > time.Hour {
		var count uint64
		var minTime time.Time
		if err := conn.QueryRow(ctx, "SELECT count(), toDateTime(min(time)) FROM "+RawTable).Scan(&count, &minTime); err != nil {
			return from, to, fmt.Errorf("读取日志起始时间: %w", err)
		}
		earliest = minTime
		if count == 0 {
			earliest = now
		}
		m.mu.Lock()
		m.earliest, m.earliestAt = earliest, now
		m.mu.Unlock()
	}
	// Nothing to roll up before the log begins. The first, partial hour stays raw.
	if first := hourCeil(earliest); first.After(from) {
		from = first
	}
	return from, to, nil
}

// pendingHours lists the hours in [from, to) not rolled up yet, newest first, so the
// ranges people look at most become fast first.
func (m *Manager) pendingHours(from, to time.Time) []time.Time {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var pending []time.Time
	for h := to.Add(-time.Hour); !h.Before(from); h = h.Add(-time.Hour) {
		if _, ok := m.done[h.Unix()]; !ok {
			pending = append(pending, h)
		}
	}
	return pending
}

// RunOnce rolls up some of the missing hours. It reports whether more work is waiting.
func (m *Manager) RunOnce(ctx context.Context) bool {
	conn, err := m.db.GetConn()
	if err != nil {
		return m.fail("连接 ClickHouse", err)
	}
	ctx = m.longQuery(ctx)

	m.mu.Lock()
	m.working, m.lastRunAt = true, m.now()
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		m.working = false
		m.mu.Unlock()
	}()

	if err := m.prepare(ctx, conn); err != nil {
		return m.fail("准备", err)
	}
	cfg := config.GetRollupConfig()
	from, to, err := m.window(ctx, conn, cfg.BackfillDays)
	if err != nil {
		return m.fail("确定范围", err)
	}
	pending := m.pendingHours(from, to)
	for i, hour := range pending {
		if i == hoursPerRun || ctx.Err() != nil || !config.GetRollupConfig().Enabled {
			return true
		}
		if err := m.rollHour(ctx, conn, hour); err != nil {
			return m.fail(fmt.Sprintf("汇总 %s", hour.Format("2006-01-02 15:04 UTC")), err)
		}
	}
	m.mu.Lock()
	m.lastError = ""
	m.mu.Unlock()
	return false
}

// rollHour aggregates one finished hour of raw log. The hour only counts once its
// marker row is written, so a crash in the middle leaves it to be redone cleanly.
func (m *Manager) rollHour(ctx context.Context, conn driver.Conn, hour time.Time) error {
	next := hour.Add(time.Hour)

	// Leftovers of an attempt that did not finish would be counted twice.
	clear := func(table string) error {
		var stale uint64
		if err := conn.QueryRow(ctx, "SELECT count() FROM "+table+" WHERE bucket = ?", hour).Scan(&stale); err != nil {
			return err
		}
		if stale == 0 {
			return nil
		}
		if err := conn.Exec(ctx, "ALTER TABLE "+table+" DELETE WHERE bucket = ? SETTINGS mutations_sync = 2", hour); err != nil {
			return fmt.Errorf("清理未完成的汇总: %w", err)
		}
		return nil
	}
	for _, table := range []string{HostTable, NodeTable} {
		if err := clear(table); err != nil {
			return err
		}
	}

	// One row per host of this hour. Every host needs two distinct-count sketches while
	// the statement runs, so an hour with very many hosts may not fit in the query
	// memory limit; in that case the hosts are aggregated in slices instead.
	insertHosts := func(shards int) error {
		for shard := 0; shard < shards; shard++ {
			query := `
				INSERT INTO ` + HostTable + `
				SELECT ? AS bucket, host, count() AS requests,
				       ` + HostUsersState + ` AS users, ` + HostIPsState + ` AS ips, toDateTime(max(time)) AS last_seen
				FROM ` + RawTable + `
				WHERE time >= ? AND time < ?`
			args := []interface{}{hour, hour, next}
			if shards > 1 {
				query += " AND cityHash64(host) % ? = ?"
				args = append(args, shards, shard)
			}
			if err := conn.Exec(ctx, query+" GROUP BY host", args...); err != nil {
				return err
			}
		}
		return nil
	}
	if err := insertHosts(1); err != nil {
		if !isMemoryLimit(err) {
			return err
		}
		if err := clear(HostTable); err != nil {
			return err
		}
		if err := insertHosts(hostShards); err != nil {
			return err
		}
	}
	if err := conn.Exec(ctx, `
		INSERT INTO `+NodeTable+`
		SELECT ? AS bucket, `+NodeExpr+` AS node_id, count() AS requests,
		       `+NodeUsersState+` AS users, `+NodeIPsState+` AS ips
		FROM `+RawTable+`
		WHERE time >= ? AND time < ?
		GROUP BY node_id`, hour, hour, next); err != nil {
		return err
	}
	if err := conn.Exec(ctx, "INSERT INTO "+StateTable+" VALUES (?, now())", hour); err != nil {
		return err
	}

	m.mu.Lock()
	m.done[hour.Unix()] = struct{}{}
	m.mu.Unlock()
	return nil
}

// Plan says how to answer a query over [start, end]: which whole hours [MidStart,
// MidEnd) to read from the rollup, with [start, MidStart) and [MidEnd, end] left to
// the raw log. ok is false when the rollup cannot help and the raw log should be
// queried as before.
type Plan struct {
	Start, MidStart, MidEnd, End time.Time
}

func (m *Manager) Plan(start, end time.Time) (Plan, bool) {
	if !config.GetRollupConfig().Enabled || start.IsZero() || end.IsZero() {
		return Plan{}, false
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	if !m.loaded || !m.tzAligned {
		return Plan{}, false
	}
	midStart, limit := hourCeil(start), hourFloor(end)
	// Take rolled-up hours from the start of the range for as long as they are contiguous.
	midEnd := midStart
	for midEnd.Before(limit) {
		if _, ok := m.done[midEnd.Unix()]; !ok {
			break
		}
		midEnd = midEnd.Add(time.Hour)
	}
	if midEnd.Sub(midStart) < MinFullHours*time.Hour || end.Sub(midEnd) > maxRawTail {
		return Plan{}, false
	}
	return Plan{Start: start, MidStart: midStart, MidEnd: midEnd, End: end}, true
}

// TableStat is the size of one rollup table.
type TableStat struct {
	Name  string `json:"name"`
	Rows  uint64 `json:"rows"`
	Bytes uint64 `json:"bytes"`
}

// Status describes the rollup for the settings page.
type Status struct {
	Enabled         bool        `json:"enabled"`
	BackfillDays    int         `json:"backfill_days"`
	TablesReady     bool        `json:"tables_ready"`
	TimezoneAligned bool        `json:"timezone_aligned"`
	Working         bool        `json:"working"`
	DoneHours       int         `json:"done_hours"`    // rolled-up hours inside the wanted window
	PendingHours    int         `json:"pending_hours"` // hours in the window still to do
	CoveredFrom     string      `json:"covered_from"`  // the contiguous rolled-up stretch ending most recently, UTC+8
	CoveredTo       string      `json:"covered_to"`
	LastError       string      `json:"last_error"`
	LastRunAt       string      `json:"last_run_at"`
	Tables          []TableStat `json:"tables"`
}

// Status reports progress. It reads table sizes from ClickHouse when it can.
func (m *Manager) Status(ctx context.Context, format func(time.Time) string) Status {
	cfg := config.GetRollupConfig()
	st := Status{Enabled: cfg.Enabled, BackfillDays: cfg.BackfillDays, Tables: []TableStat{}}

	m.mu.RLock()
	st.TablesReady, st.TimezoneAligned, st.Working, st.LastError = m.tablesReady, m.tzAligned, m.working, m.lastError
	if !m.lastRunAt.IsZero() {
		st.LastRunAt = format(m.lastRunAt)
	}
	hours := make([]int64, 0, len(m.done))
	for h := range m.done {
		hours = append(hours, h)
	}
	earliest := m.earliest
	m.mu.RUnlock()

	now := m.now()
	to := hourFloor(now.Add(-grace))
	from := hourFloor(now.Add(-time.Duration(max(cfg.BackfillDays, 1)) * 24 * time.Hour))
	if first := hourCeil(earliest); !earliest.IsZero() && first.After(from) {
		from = first
	}
	sort.Slice(hours, func(i, j int) bool { return hours[i] > hours[j] })
	doneSet := make(map[int64]struct{}, len(hours))
	for _, h := range hours {
		doneSet[h] = struct{}{}
		if h >= from.Unix() && h < to.Unix() {
			st.DoneHours++
		}
	}
	if total := int(to.Sub(from) / time.Hour); total > st.DoneHours {
		st.PendingHours = total - st.DoneHours
	}
	if len(hours) > 0 {
		newest := hours[0]
		oldest := newest
		for {
			if _, ok := doneSet[oldest-3600]; !ok {
				break
			}
			oldest -= 3600
		}
		st.CoveredFrom = format(time.Unix(oldest, 0))
		st.CoveredTo = format(time.Unix(newest+3600, 0))
	}

	if conn, err := m.db.GetConn(); err == nil {
		rows, err := conn.Query(ctx, `
			SELECT table, sum(rows), sum(bytes_on_disk)
			FROM system.parts
			WHERE active AND database = 'default' AND table IN ('access_log_rollup_host', 'access_log_rollup_node')
			GROUP BY table ORDER BY table`)
		if err == nil {
			defer rows.Close()
			for rows.Next() {
				var t TableStat
				if rows.Scan(&t.Name, &t.Rows, &t.Bytes) == nil {
					st.Tables = append(st.Tables, t)
				}
			}
		}
	}
	return st
}

// DropTables removes everything the rollup created. The raw log is not touched.
func (m *Manager) DropTables(ctx context.Context) error {
	conn, err := m.db.GetConn()
	if err != nil {
		return err
	}
	for _, table := range []string{HostTable, NodeTable, StateTable} {
		if err := conn.Exec(ctx, "DROP TABLE IF EXISTS "+table+" SYNC"); err != nil {
			return err
		}
	}
	m.mu.Lock()
	m.done, m.loaded, m.tablesReady, m.lastError = make(map[int64]struct{}), false, false, ""
	m.mu.Unlock()
	return nil
}
