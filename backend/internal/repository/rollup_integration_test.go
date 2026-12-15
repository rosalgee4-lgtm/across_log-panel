package repository

import (
	"context"
	"crypto/rand"
	"fmt"
	"os"
	"reflect"
	"strconv"
	"testing"
	"time"

	"access-log-analytics/internal/config"
	"access-log-analytics/internal/database"
	"access-log-analytics/internal/model"
	"access-log-analytics/internal/rollup"
)

// TestRollupMatchesRawLog runs against a real, disposable ClickHouse and checks every
// query answered through the rollup against the raw log: request counts, rankings,
// buckets and last-seen times must be identical, and the estimated distinct counts
// (users, IPs) must be within the sketches' error.
//
// It REPLACES default.access_log and the rollup tables, so it only runs when asked to:
//
//	ROLLUP_TEST_CLICKHOUSE=127.0.0.1:8123 ROLLUP_TEST_PASSWORD=... go test ./internal/repository/ -run Rollup
//
// and only against a loopback address.
func TestRollupMatchesRawLog(t *testing.T) {
	addr := os.Getenv("ROLLUP_TEST_CLICKHOUSE")
	if addr == "" {
		t.Skip("set ROLLUP_TEST_CLICKHOUSE to run against a disposable ClickHouse")
	}
	host, portStr, ok := cutLast(addr, ":")
	if !ok || (host != "127.0.0.1" && host != "localhost") {
		t.Fatalf("refusing to reset tables on %q: only a loopback ClickHouse is allowed", addr)
	}
	port, _ := strconv.Atoi(portStr)

	t.Chdir(t.TempDir())
	t.Setenv("ADMIN_USER", "fixture-user")
	t.Setenv("ADMIN_PASSWORD", rand.Text())
	t.Setenv("JWT_SECRET", "")
	if _, err := config.InitConfig(); err != nil {
		t.Fatal(err)
	}
	db := database.GetCKManager()
	if err := db.Connect(model.ClickHouseConfig{Protocol: "http", Host: host, Port: port, Database: "default", Username: "default", Password: os.Getenv("ROLLUP_TEST_PASSWORD")}); err != nil {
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

	// 30 hours of log ending now: a few busy hosts, a long tail, users on several IPs.
	exec(`CREATE TABLE IF NOT EXISTS default.access_log (
		time DateTime, network LowCardinality(String), node_id Int32, user_id Int64,
		user_ip String, host String, dest_ip String, dest_port UInt16
	) ENGINE = MergeTree PARTITION BY toYYYYMM(time) ORDER BY (time, host, user_id)`)
	exec(`TRUNCATE TABLE default.access_log`)
	exec(`INSERT INTO default.access_log
		SELECT now() - toIntervalSecond(rand(1) % (30 * 3600)), 'tcp', toInt32(1 + rand(2) % 6), toInt64(10001 + rand(3) % 20000),
		       IPv4NumToString(toUInt32(1900000000 + rand(4) % 100000)),
		       if(rand(5) % 100 < 50, ['a.example.com', 'b.example.com', 'c.example.com', '10.1.2.3'][1 + rand(6) % 4], concat('h', toString(rand(7) % 3000), '.example.net')),
		       '1.2.3.4', 443
		FROM numbers(400000)`)

	mgr := rollup.Default()
	if err := config.SetRollupConfig(model.RollupConfig{Enabled: true, BackfillDays: 2}); err != nil {
		t.Fatal(err)
	}
	if err := mgr.DropTables(ctx); err != nil {
		t.Fatal(err)
	}
	build := func() {
		t.Helper()
		for i := 0; mgr.RunOnce(ctx); i++ {
			if i > 20 {
				t.Fatal("rollup never finished")
			}
		}
		if st := mgr.Status(ctx, func(tm time.Time) string { return tm.UTC().Format(time.RFC3339) }); st.LastError != "" || st.PendingHours != 0 || st.DoneHours < 25 {
			t.Fatalf("rollup not complete: %+v", st)
		}
	}
	build()

	count := func(table string) uint64 {
		var n uint64
		if err := conn.QueryRow(ctx, "SELECT count() FROM "+table).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	hostRows, nodeRows := count(rollup.HostTable), count(rollup.NodeTable)
	build() // running again must not add anything
	if count(rollup.HostTable) != hostRows || count(rollup.NodeTable) != nodeRows {
		t.Fatal("a second run changed the rollup tables")
	}

	repo := NewAccessLogRepository()
	now := time.Now().UTC()
	ranges := map[string][2]time.Time{
		"last 24h, ends now":         {now.Add(-24 * time.Hour), now},
		"last 7h, ends now":          {now.Add(-7 * time.Hour), now},
		"odd minutes on both ends":   {now.Add(-20*time.Hour - 17*time.Minute - 3*time.Second), now.Add(-2*time.Hour - 41*time.Minute)},
		"exact hour boundaries":      {now.Truncate(time.Hour).Add(-12 * time.Hour), now.Truncate(time.Hour).Add(-3 * time.Hour)},
		"starts before the log does": {now.Add(-47 * time.Hour), now.Add(-90 * time.Minute)},
	}
	compare := func(label string) {
		t.Helper()
		for name, rng := range ranges {
			start, end := rng[0], rng[1]
			plan, ok := mgr.Plan(start, end)
			if !ok {
				// The range that starts before the log has no rolled-up hours at its start;
				// it must simply be answered from the raw log.
				if name == "starts before the log does" {
					continue
				}
				t.Fatalf("%s / %s: the rollup was not used", label, name)
			}
			if plan.MidEnd.Sub(plan.MidStart) < rollup.MinFullHours*time.Hour {
				t.Fatalf("%s / %s: plan uses too few hours: %+v", label, name, plan)
			}

			// Hybrid answers, called directly so that a silent fallback cannot hide a failure.
			hOverview, err := repo.overviewFromRollup(ctx, conn, plan)
			check(t, label, name, "overview (rollup)", err)
			hHour, err := repo.trendFromRollup(ctx, conn, plan, "INTERVAL 1 HOUR")
			check(t, label, name, "hourly trend (rollup)", err)
			hDay, err := repo.trendFromRollup(ctx, conn, plan, "INTERVAL 1 DAY")
			check(t, label, name, "daily trend (rollup)", err)
			hHosts, err := repo.hostRankingFromRollup(ctx, conn, plan, 25)
			check(t, label, name, "host ranking (rollup)", err)
			hNodes, err := repo.nodeRankingFromRollup(ctx, conn, plan, 50)
			check(t, label, name, "node ranking (rollup)", err)

			// The same questions answered from the raw log only.
			if err := config.SetRollupConfig(model.RollupConfig{Enabled: false, BackfillDays: 2}); err != nil {
				t.Fatal(err)
			}
			rOverview, err := repo.GetDashboardOverview(ctx, start, end)
			check(t, label, name, "overview (raw)", err)
			rHour, err := repo.GetTrend(ctx, start, end, "1h")
			check(t, label, name, "hourly trend (raw)", err)
			rDay, err := repo.GetTrend(ctx, start, end, "1d")
			check(t, label, name, "daily trend (raw)", err)
			rHosts, err := repo.GetHostRanking(ctx, start, end, 25, nil, nil)
			check(t, label, name, "host ranking (raw)", err)
			rNodes, err := repo.GetNodeRanking(ctx, start, end, 50)
			check(t, label, name, "node ranking (raw)", err)
			if err := config.SetRollupConfig(model.RollupConfig{Enabled: true, BackfillDays: 2}); err != nil {
				t.Fatal(err)
			}

			if rOverview.TotalRequests == 0 || len(rHosts) != 25 || len(rNodes) != 6 || len(rHour) < 5 {
				t.Fatalf("%s / %s: the raw answer is empty, the comparison would prove nothing: %+v, %d hosts, %d nodes", label, name, rOverview, len(rHosts), len(rNodes))
			}
			where := label + " / " + name
			// Overview: requests, hosts and nodes are exact; users and IPs are estimates.
			near(t, where, "overview users", hOverview.ActiveUsers, rOverview.ActiveUsers, nodeTolerance)
			near(t, where, "overview IPs", hOverview.UniqueIPs, rOverview.UniqueIPs, nodeTolerance)
			hOverview.ActiveUsers, hOverview.UniqueIPs = rOverview.ActiveUsers, rOverview.UniqueIPs
			same(t, label, name, "overview (exact fields)", hOverview, rOverview)

			for kind, pair := range map[string][2][]model.TrendPoint{"hourly trend": {hHour, rHour}, "daily trend": {hDay, rDay}} {
				got, want := pair[0], pair[1]
				if len(got) != len(want) {
					t.Fatalf("%s / %s: %d buckets from the rollup, %d from the raw log", where, kind, len(got), len(want))
				}
				for i := range got {
					near(t, where, kind+" users "+want[i].BucketLocal, got[i].Users, want[i].Users, nodeTolerance)
					got[i].Users = want[i].Users
				}
				same(t, label, name, kind+" (buckets and requests)", got, want)
			}

			if len(hHosts) != len(rHosts) {
				t.Fatalf("%s: %d hosts from the rollup, %d from the raw log", where, len(hHosts), len(rHosts))
			}
			for i := range hHosts {
				near(t, where, "host users "+rHosts[i].Host, hHosts[i].Users, rHosts[i].Users, hostTolerance)
				near(t, where, "host IPs "+rHosts[i].Host, hHosts[i].IPs, rHosts[i].IPs, hostTolerance)
				hHosts[i].Users, hHosts[i].IPs = rHosts[i].Users, rHosts[i].IPs
			}
			same(t, label, name, "host ranking (order, requests, last seen)", hHosts, rHosts)

			if len(hNodes) != len(rNodes) {
				t.Fatalf("%s: %d nodes from the rollup, %d from the raw log", where, len(hNodes), len(rNodes))
			}
			for i := range hNodes {
				near(t, where, fmt.Sprintf("node %d users", rNodes[i].NodeID), hNodes[i].Users, rNodes[i].Users, nodeTolerance)
				near(t, where, fmt.Sprintf("node %d IPs", rNodes[i].NodeID), hNodes[i].IPs, rNodes[i].IPs, nodeTolerance)
				hNodes[i].Users, hNodes[i].IPs = rNodes[i].Users, rNodes[i].IPs
			}
			same(t, label, name, "node ranking (order, requests)", hNodes, rNodes)

			// And through the public method, which is what the pages call.
			viaRepo, err := repo.GetHostRanking(ctx, start, end, 25, nil, nil)
			check(t, label, name, "host ranking (public)", err)
			if len(viaRepo) != len(rHosts) || viaRepo[0].Host != rHosts[0].Host || viaRepo[0].Requests != rHosts[0].Requests {
				t.Fatalf("%s: the public method disagrees with the raw log", where)
			}
		}
	}
	compare("fresh rollup")
	t.Logf("largest error of an estimated distinct count so far: %.2f%%", worstError*100)
	if worstError == 0 {
		t.Log("note: every distinct count matched exactly; the data may be too small to exercise the estimator")
	}

	// An hour that was half written when the panel stopped: rows in the tables, no marker.
	victim := now.Truncate(time.Hour).Add(-5 * time.Hour)
	exec("ALTER TABLE "+rollup.StateTable+" DELETE WHERE bucket = ? SETTINGS mutations_sync = 2", victim)
	exec("INSERT INTO "+rollup.HostTable+" SELECT bucket, host, requests, users, ips, last_seen FROM "+rollup.HostTable+" WHERE bucket = ?", victim)
	restarted := rollup.New(db)
	for i := 0; restarted.RunOnce(ctx); i++ {
		if i > 20 {
			t.Fatal("rollup never finished after the simulated crash")
		}
	}
	for mgr.RunOnce(ctx) { // let the shared manager see the repaired state too
	}
	if got := count(rollup.HostTable); got != hostRows {
		t.Fatalf("leftovers of an interrupted hour were not cleaned up: %d rows, want %d", got, hostRows)
	}
	if err := mgr.DropTables(ctx); err != nil { // reload the shared manager from scratch
		t.Fatal(err)
	}
	build()
	compare("after an interrupted hour and a rebuild")

	// Dropping the tables while enabled must not break the pages: they fall back to the raw log.
	exec("DROP TABLE " + rollup.HostTable + " SYNC")
	start, end := now.Add(-24*time.Hour), now
	if list, err := repo.GetHostRanking(ctx, start, end, 5, nil, nil); err != nil || len(list) != 5 {
		t.Fatalf("no fallback to the raw log when the rollup table is gone: %v, %d rows", err, len(list))
	}
	if err := mgr.DropTables(ctx); err != nil {
		t.Fatal(err)
	}
}

// Allowed relative error of the estimated distinct counts, a little above the largest
// error measured for each sketch size (0.9% for the node table, 3.6% for the host table).
const (
	nodeTolerance = 0.015
	hostTolerance = 0.045
)

var worstError float64

func near(t *testing.T, where, what string, got, want int64, tolerance float64) {
	t.Helper()
	if want == 0 {
		if got != 0 {
			t.Errorf("%s / %s: %d from the rollup, 0 from the raw log", where, what, got)
		}
		return
	}
	diff := float64(got-want) / float64(want)
	if diff < 0 {
		diff = -diff
	}
	if diff > worstError {
		worstError = diff
	}
	if diff > tolerance {
		t.Errorf("%s / %s: %d from the rollup, %d from the raw log (%.2f%% off, allowed %.1f%%)", where, what, got, want, diff*100, tolerance*100)
	}
}

func cutLast(s, sep string) (string, string, bool) {
	for i := len(s) - 1; i >= 0; i-- {
		if string(s[i]) == sep {
			return s[:i], s[i+1:], true
		}
	}
	return s, "", false
}

func check(t *testing.T, label, name, what string, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("%s / %s / %s: %v", label, name, what, err)
	}
}

func same(t *testing.T, label, name, what string, got, want interface{}) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s / %s / %s differs\n rollup: %s\n    raw: %s", label, name, what, clip(got), clip(want))
	}
}

func clip(v interface{}) string {
	s := fmt.Sprintf("%+v", v)
	if len(s) > 600 {
		return s[:600] + " …"
	}
	return s
}
