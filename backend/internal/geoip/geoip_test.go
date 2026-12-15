package geoip

import (
	"bytes"
	"compress/gzip"
	"net/netip"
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
	if st := r.Status(); !st.ASN {
		t.Fatalf("embedded ASN table not loaded: %+v", st)
	}
	for ip, want := range map[string]struct {
		owner string
		cloud bool
	}{
		"47.96.1.1":     {"阿里云", true},
		"47.250.1.1":    {"阿里云", true},
		"119.29.29.29":  {"腾讯云", true},
		"121.36.1.1":    {"华为云", true},
		"8.8.8.8":       {"Google", true},
		"52.95.110.1":   {"亚马逊 AWS", true},
		"13.107.42.14":  {"微软 Azure", true},
		"113.92.157.29": {"电信", false}, // an access network is named but is not a cloud
		"202.106.0.20":  {"联通", false},
		"192.168.1.1":   {"", false},
		"not-an-ip":     {"", false},
		// These have no operator in the location database; the AS table identifies them.
		"1.1.1.1":        {"Cloudflare", true},
		"45.76.1.1":      {"Vultr", true},
		"149.154.167.50": {"Telegram", true},
		"132.145.1.1":    {"甲骨文云", true},
		"47.181.222.164": {"Frontier Communications of America, Inc.", false},
		"51.15.1.1":      {"Scaleway SAS", false},
		// The AS table also covers IPv6, even without the optional IPv6 location database.
		"2606:4700:4700::1111": {"Cloudflare", true},
		"2408:8207:2719::1":    {"联通", false},
	} {
		loc := r.Lookup(ip)
		if loc.Owner() != want.owner || loc.IsCloud() != want.cloud {
			t.Errorf("%s: owner %q cloud %v, want %q %v (isp %q, AS%d %q)", ip, loc.Owner(), loc.IsCloud(), want.owner, want.cloud, loc.ISP, loc.ASN, loc.ASName)
		}
	}
}

func gz(t *testing.T, text string) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := gzip.NewWriter(&buf)
	_, _ = w.Write([]byte(text))
	_ = w.Close()
	return buf.Bytes()
}

func TestASNTableLookup(t *testing.T) {
	table, err := loadASNTable(gz(t, "10.0.2.0\t10.0.2.255\t65002\tZZ\tTWO - Second Org\n"+
		"10.0.0.0\t10.0.0.255\t65001\tZZ\tONE - First Org\n"+
		"10.0.1.0\t10.0.1.255\t0\tNone\tNot routed\n"+
		"2001:db8::\t2001:db8::ffff\t65003\tZZ\tSIX - Sixth Org\n"+
		"broken line\n"))
	if err != nil {
		t.Fatal(err)
	}
	for ip, want := range map[string]uint32{
		"10.0.0.0": 65001, "10.0.0.255": 65001, // both ends of a range
		"10.0.1.7":      0, // not routed
		"10.0.2.9":      65002,
		"9.255.255.255": 0, "10.0.3.0": 0, // just outside
		"2001:db8::1": 65003, "2001:db8::1:0": 0, "::1": 0,
	} {
		if asn, name := table.lookup(netip.MustParseAddr(ip)); asn != want || (asn != 0) != (name != "") {
			t.Errorf("%s -> AS%d %q, want AS%d", ip, asn, name, want)
		}
	}
	if _, name := table.lookup(netip.MustParseAddr("10.0.2.9")); name != "TWO - Second Org" {
		t.Errorf("description lost: %q", name)
	}
	var none *asnTable
	if asn, _ := none.lookup(netip.MustParseAddr("10.0.0.1")); asn != 0 {
		t.Error("a missing table must answer nothing")
	}
}

func TestASNDataDirOverride(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, asnFileName), gz(t, "113.92.0.0\t113.92.255.255\t64999\tZZ\tOVERRIDE - Override Org\n"), 0600); err != nil {
		t.Fatal(err)
	}
	r := Load(dir)
	if loc := r.Lookup("113.92.157.29"); loc.ASN != 64999 || r.Status().ASNSource == "内置" {
		t.Fatalf("data directory copy not used: AS%d, %+v", loc.ASN, r.Status())
	}
	// A broken copy must not take the feature down.
	if err := os.WriteFile(filepath.Join(dir, asnFileName), []byte("not gzip"), 0600); err != nil {
		t.Fatal(err)
	}
	r = Load(dir)
	if loc := r.Lookup("113.92.157.29"); loc.ASN != 4134 || r.Status().ASNSource != "内置" {
		t.Fatalf("did not fall back to the embedded table: AS%d, %+v", loc.ASN, r.Status())
	}
}

func TestProvinceFromSubdivision(t *testing.T) {
	for _, c := range []struct{ iso, name, want string }{
		{"", "Guangdong", "广东"},
		{"", "Shanxi", "山西"},
		{"", "Shaanxi", "陕西"}, // one letter apart from 山西
		{"", "Inner Mongolia", "内蒙古"},
		{"", "Inner Mongolia Autonomous Region", "内蒙古"},
		{"", "Guangxi Zhuang Autonomous Region", "广西"},
		{"", "Xinjiang Uygur Autonomous Region", "新疆"},
		{"", "Tibet", "西藏"},
		{"", " beijing ", "北京"},
		{"GD", "whatever", "广东"}, // an ISO code wins over the name
		{"sn", "", "陕西"},
		{"", "California", ""},
		{"", "", ""},
	} {
		if got := provinceFromSubdivision(c.iso, c.name); got != c.want {
			t.Errorf("provinceFromSubdivision(%q, %q) = %q, want %q", c.iso, c.name, got, c.want)
		}
	}
}

func TestCrossCheck(t *testing.T) {
	r := Load(t.TempDir())
	if r.Status().Alt {
		t.Fatal("a second database was loaded from an empty data directory")
	}
	guangdong := r.Lookup("113.92.157.29")
	if alt, check := r.CrossCheck("113.92.157.29", guangdong); alt != "" || check != "" {
		t.Fatalf("cross-check produced a result without a second database: %q %q", alt, check)
	}

	// A second database that falls back to Beijing for what it cannot place (as DB-IP does).
	answers := map[string]string{"113.92.157.29": "广东", "36.112.0.1": "北京", "222.82.0.1": "北京", "202.103.24.68": "湖南", "8.8.8.8": ""}
	r.UseAltSource("test-db", "北京", func(addr netip.Addr) string { return answers[addr.String()] })
	for ip, want := range map[string][2]string{
		"113.92.157.29":        {"广东", CheckConfirmed},
		"::ffff:113.92.157.29": {"广东", CheckConfirmed},
		"36.112.0.1":           {"北京", CheckConfirmed},  // really Beijing in both
		"222.82.0.1":           {"北京", CheckUnverified}, // main says 新疆; "Beijing" is only the fallback
		"202.103.24.68":        {"湖南", CheckConflict},   // main says 湖北
		"219.141.136.10":       {"", CheckUnverified},   // the second database has nothing
		"8.8.8.8":              {"", ""},                // not a mainland province: nothing to confirm
		"192.168.1.1":          {"", ""},
		"not-an-ip":            {"", ""},
	} {
		alt, check := r.CrossCheck(ip, r.Lookup(ip))
		if alt != want[0] || check != want[1] {
			t.Errorf("%s: alt %q check %q, want %q %q", ip, alt, check, want[0], want[1])
		}
	}

	// A source without a fallback province: Beijing against another province is a real conflict.
	r.UseAltSource("strict-db", "", func(addr netip.Addr) string { return answers[addr.String()] })
	if _, check := r.CrossCheck("222.82.0.1", r.Lookup("222.82.0.1")); check != CheckConflict {
		t.Errorf("without a fallback province the mismatch must be a conflict, got %q", check)
	}
}

func TestBrokenSecondDatabaseIsIgnored(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "dbip-city-lite.mmdb"), []byte("not an mmdb file"), 0600); err != nil {
		t.Fatal(err)
	}
	r := Load(dir)
	if r.Status().Alt {
		t.Fatal("a corrupt second database was loaded")
	}
	if r.Lookup("113.92.157.29").Region() != "广东" {
		t.Fatal("the main database stopped working")
	}
}
