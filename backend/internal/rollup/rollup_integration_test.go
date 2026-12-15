package rollup

import (
	"context"
	"crypto/rand"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"access-log-analytics/internal/config"
	"access-log-analytics/internal/database"
	"access-log-analytics/internal/model"
	"github.com/ClickHouse/clickhouse-go/v2"
)

// TestHourWithTooManyHostsForOneStatement runs against a real, disposable ClickHouse
// (see the note in internal/repository/rollup_integration_test.go; run the two with
// `go test -p 1` because both replace default.access_log):
//
//	ROLLUP_TEST_CLICKHOUSE=127.0.0.1:8123 ROLLUP_TEST_PASSWORD=... go test -p 1 ./internal/rollup/ -run TooManyHosts
//
// An hour with a very large number of hosts cannot be aggregated in one statement
// under a tight query memory limit. The worker must then aggregate it in slices and
// still produce exactly the same rollup.
func TestHourWithTooManyHostsForOneStatement(t *testing.T) {
	addr := os.Getenv("ROLLUP_TEST_CLICKHOUSE")
	if addr == "" {
		t.Skip("set ROLLUP_TEST_CLICKHOUSE to run against a disposable ClickHouse")
	}
	i := strings.LastIndex(addr, ":")
	if i < 0 || (addr[:i] != "127.0.0.1" && addr[:i] != "localhost") {
		t.Fatalf("refusing to reset tables on %q: only a loopback ClickHouse is allowed", addr)
	}
	port, _ := strconv.Atoi(addr[i+1:])

	t.Chdir(t.TempDir())
	t.Setenv("ADMIN_USER", "fixture-user")
	t.Setenv("ADMIN_PASSWORD", rand.Text())
	t.Setenv("JWT_SECRET", "")
	if _, err := config.InitConfig(); err != nil {
		t.Fatal(err)
	}
	if err := config.SetRollupConfig(model.RollupConfig{Enabled: true, BackfillDays: 1}); err != nil {
		t.Fatal(err)
	}
	db := database.GetCKManager()
	if err := db.Connect(model.ClickHouseConfig{Protocol: "http", Host: addr[:i], Port: port, Database: "default", Username: "default", Password: os.Getenv("ROLLUP_TEST_PASSWORD")}); err != nil {
		t.Fatal(err)
	}
	conn, _ := db.GetConn()
	ctx := context.Background()
	exec := func(query string, args ...interface{}) {
		t.Helper()
		if err := conn.Exec(ctx, query, args...); err != nil {
			t.Fatalf("%v\n%s", err, query)
		}
	}

	// One finished hour holding 1,600,000 different hosts.
	hour := time.Now().UTC().Truncate(time.Hour).Add(-3 * time.Hour)
	exec(`CREATE TABLE IF NOT EXISTS default.access_log (
		time DateTime, network LowCardinality(String), node_id Int32, user_id Int64,
		user_ip String, host String, dest_ip String, dest_port UInt16
	) ENGINE = MergeTree PARTITION BY toYYYYMM(time) ORDER BY (time, host, user_id)`)
	exec(`TRUNCATE TABLE default.access_log`)
	exec(`INSERT INTO default.access_log
		SELECT ? + toIntervalSecond(number % 3600), 'tcp', toInt32(1 + number % 4), toInt64(10001 + number % 3000),
		       IPv4NumToString(toUInt32(1900000000 + number % 20000)), concat('h', toString(number % 1600000), '.example.net'), '1.2.3.4', 443
		FROM numbers(4800000)`, hour)

	const limit = 120_000_000 // bytes of memory per statement
	limited := clickhouse.Context(ctx, clickhouse.WithSettings(clickhouse.Settings{"max_memory_usage": limit, "max_bytes_before_external_group_by": 0, "max_bytes_ratio_before_external_group_by": 0}))

	// Precondition: aggregating the hour's hosts in one statement really does not fit.
	rows, err := conn.Query(limited, `SELECT host, `+HostUsersState+`, `+HostIPsState+` FROM `+RawTable+` WHERE time >= ? AND time < ? GROUP BY host FORMAT Null`, hour, hour.Add(time.Hour))
	if err == nil {
		for rows.Next() {
		}
		err = rows.Err()
		rows.Close()
	}
	if !isMemoryLimit(err) {
		t.Fatalf("the single statement fits in %d bytes, so this test would prove nothing (error: %v)", limit, err)
	}

	m := New(db)
	m.extraSettings = clickhouse.Settings{"max_memory_usage": limit, "max_bytes_before_external_group_by": 0, "max_bytes_ratio_before_external_group_by": 0}
	if err := m.DropTables(ctx); err != nil {
		t.Fatal(err)
	}
	for n := 0; m.RunOnce(ctx); n++ {
		if n > 10 {
			t.Fatal("rollup never finished")
		}
	}
	m.mu.RLock()
	lastError, _, done := m.lastError, m.loaded, len(m.done)
	m.mu.RUnlock()
	if lastError != "" || done == 0 {
		t.Fatalf("rollup failed under the memory limit: %q (hours done: %d)", lastError, done)
	}

	// The sliced rollup of that hour must equal the raw log.
	var rollupHosts, rollupRequests, rollupUsers, rollupIPs uint64
	if err := conn.QueryRow(ctx, `SELECT count(), sum(requests), `+HostMerge+`(users), `+HostMerge+`(ips) FROM `+HostTable+` WHERE bucket = ?`, hour).
		Scan(&rollupHosts, &rollupRequests, &rollupUsers, &rollupIPs); err != nil {
		t.Fatal(err)
	}
	var rawHosts, rawRequests, rawUsers, rawIPs uint64
	if err := conn.QueryRow(ctx, `SELECT uniqExact(host), count(), uniqExact(user_id), uniqExact(user_ip) FROM `+RawTable+` WHERE time >= ? AND time < ?`, hour, hour.Add(time.Hour)).
		Scan(&rawHosts, &rawRequests, &rawUsers, &rawIPs); err != nil {
		t.Fatal(err)
	}
	if rawHosts != 1600000 || rawRequests != 4800000 {
		t.Fatalf("test data is not what was intended: %d hosts, %d requests", rawHosts, rawRequests)
	}
	off := func(got, want uint64) float64 {
		d := float64(got) - float64(want)
		if d < 0 {
			d = -d
		}
		return d / float64(want)
	}
	// Hosts and requests are exact; users and IPs are sketches (about 1.6% error).
	if rollupHosts != rawHosts || rollupRequests != rawRequests || off(rollupUsers, rawUsers) > 0.05 || off(rollupIPs, rawIPs) > 0.05 {
		t.Fatalf("sliced rollup differs from the raw log: hosts %d/%d requests %d/%d users %d/%d ips %d/%d",
			rollupHosts, rawHosts, rollupRequests, rawRequests, rollupUsers, rawUsers, rollupIPs, rawIPs)
	}
	var duplicates uint64
	if err := conn.QueryRow(ctx, `SELECT count() FROM (SELECT host FROM `+HostTable+` WHERE bucket = ? GROUP BY host HAVING count() > 1)`, hour).Scan(&duplicates); err != nil || duplicates != 0 {
		t.Fatalf("hosts written more than once: %d (%v)", duplicates, err)
	}
	if err := m.DropTables(ctx); err != nil {
		t.Fatal(err)
	}
}
