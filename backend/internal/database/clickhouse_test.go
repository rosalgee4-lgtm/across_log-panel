package database

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"
)

// fakeConn stands in for a ClickHouse connection whose server can be down or up.
type fakeConn struct {
	driver.Conn
	down    atomic.Bool
	queries atomic.Int32
}

type fakeRow struct{ err error }

func (r fakeRow) Err() error { return r.err }
func (r fakeRow) Scan(dest ...any) error {
	if r.err == nil {
		*(dest[0].(*string)) = "26.1.1.1"
	}
	return r.err
}
func (r fakeRow) ScanStruct(any) error { return r.err }

func (c *fakeConn) QueryRow(context.Context, string, ...any) driver.Row {
	c.queries.Add(1)
	if c.down.Load() {
		return fakeRow{err: errors.New("connection refused")}
	}
	return fakeRow{}
}

func TestStatusIsRateLimitedAndRecovers(t *testing.T) {
	defer func(d time.Duration) { statusCheckInterval = d }(statusCheckInterval)
	statusCheckInterval = 40 * time.Millisecond

	conn := &fakeConn{}
	m := &ClickHouseManager{conn: conn, connected: true, lastCheck: time.Now()}

	// Polling inside the interval must not reach the database at all.
	for range 50 {
		m.GetStatus()
	}
	if n := conn.queries.Load(); n != 0 {
		t.Fatalf("%d queries sent while the last check was still fresh", n)
	}

	// The server goes away: the next due check reports it, and queries are refused.
	conn.down.Store(true)
	time.Sleep(2 * statusCheckInterval)
	if connected, _, _, lastErr := m.GetStatus(); connected || lastErr == "" {
		t.Fatal("outage not reported")
	}
	if _, err := m.GetConn(); err == nil {
		t.Fatal("GetConn succeeded while disconnected")
	}

	// It comes back: the panel must notice by itself, without the settings being saved again.
	conn.down.Store(false)
	time.Sleep(2 * statusCheckInterval)
	connected, version, _, lastErr := m.GetStatus()
	if !connected || version != "26.1.1.1" || lastErr != "" {
		t.Fatalf("did not recover after the server came back: connected=%v err=%q", connected, lastErr)
	}
	if _, err := m.GetConn(); err != nil {
		t.Fatalf("GetConn still failing after recovery: %v", err)
	}
	if n := conn.queries.Load(); n != 2 {
		t.Fatalf("expected exactly two checks, got %d", n)
	}
}
