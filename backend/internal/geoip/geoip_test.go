package geoip

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestLookupEmbeddedV4(t *testing.T) {
	r := Load(t.TempDir())
	if st := r.Status(); !st.V4 || st.V6 {
		t.Fatalf("expected only the embedded IPv4 database: %+v", st)
	}
	for _, c := range []struct{ ip, kind, region, label string }{
		{"113.92.157.29", KindChina, "广东", "广东省 深圳市"},
		{"36.112.0.1", KindChina, "北京", "北京市"},
		{"222.82.0.1", KindChina, "新疆", "新疆 乌鲁木齐市"},
		// Hong Kong / Macau / Taiwan and foreign IPs are shown but are not a province.
		{"202.81.252.1", KindOverseas, "", "香港特别行政区"},
		{"168.95.1.1", KindOverseas, "", "台湾省"},
		{" 113.92.157.29 ", KindChina, "广东", "广东省 深圳市"},
		{"::ffff:113.92.157.29", KindChina, "广东", "广东省 深圳市"},
		{"8.8.8.8", KindOverseas, "", "美国 California"},
		{"192.168.1.1", KindReserved, "", "内网 / 保留地址"},
		{"not-an-ip", KindUnknown, "", "未知"},
		{"", KindUnknown, "", "未知"},
		// Without the optional IPv6 database an IPv6 address is unknown, not an error.
		{"240e:3b7:3272:d8d0:db09:c067:8d59:539e", KindUnknown, "", "未知"},
	} {
		loc := r.Lookup(c.ip)
		if loc.Kind != c.kind || loc.Region() != c.region || loc.Label() != c.label {
			t.Errorf("%q -> %+v (region %q, label %q), want kind %s region %q label %q",
				c.ip, loc, loc.Region(), loc.Label(), c.kind, c.region, c.label)
		}
	}
}

func TestDataDirOverridesAndBadFilesAreIgnored(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "ip2region_v4.xdb"), embeddedV4, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "ip2region_v6.xdb"), []byte("not a database"), 0600); err != nil {
		t.Fatal(err)
	}
	r := Load(dir)
	st := r.Status()
	if st.V4Source != filepath.Join(dir, "ip2region_v4.xdb") {
		t.Fatalf("data directory copy not preferred: %+v", st)
	}
	if st.V6 {
		t.Fatal("corrupt IPv6 database was loaded")
	}
	if r.Lookup("113.92.157.29").Region() != "广东" {
		t.Fatal("lookup through the data directory copy failed")
	}
}

func TestConcurrentLookups(t *testing.T) {
	r := Load(t.TempDir())
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for range 2000 {
				if r.Lookup("113.92.157.29").Region() != "广东" || r.Lookup("8.8.8.8").Kind != KindOverseas {
					t.Error("inconsistent result under concurrency")
					return
				}
			}
		})
	}
	wg.Wait()
}

func TestIsIPv6(t *testing.T) {
	for ip, want := range map[string]bool{"2408:8207::1": true, "1.2.3.4": false, "::ffff:1.2.3.4": false, "x": false} {
		if IsIPv6(ip) != want {
			t.Errorf("IsIPv6(%q) != %v", ip, want)
		}
	}
}

func TestOwner(t *testing.T) {
	r := Load(t.TempDir())
	for ip, want := range map[string]struct {
		owner string
		cloud bool
	}{
		"47.96.1.1":     {"阿里云", true},
		"47.250.1.1":    {"阿里云", true}, // "Alibaba (US) Technology Co., Ltd."
		"119.29.29.29":  {"腾讯云", true},
		"121.36.1.1":    {"华为云", true},
		"8.8.8.8":       {"Google", true},
		"52.95.110.1":   {"亚马逊 AWS", true},
		"13.107.42.14":  {"微软 Azure", true},
		"113.92.157.29": {"电信", false}, // an access network keeps the operator name
		"192.168.1.1":   {"", false},
		"not-an-ip":     {"", false},
	} {
		loc := r.Lookup(ip)
		if loc.Owner() != want.owner || loc.IsCloud() != want.cloud {
			t.Errorf("%s: owner %q cloud %v, want %q %v (isp %q)", ip, loc.Owner(), loc.IsCloud(), want.owner, want.cloud, loc.ISP)
		}
	}
}
