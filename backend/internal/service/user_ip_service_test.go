package service

import (
	"fmt"
	"net/netip"
	"slices"
	"testing"
	"time"

	"access-log-analytics/internal/geoip"
	"access-log-analytics/internal/model"
)

const (
	ipGuangdong  = "113.92.157.29"
	ipGuangdong2 = "113.92.157.30"
	ipBeijing    = "36.112.0.1"
	ipUS         = "8.8.8.8"
	ipHongKong   = "202.81.252.1"
	ipPrivate    = "192.168.1.1"
	ipV6         = "2408:8207:2719::1"
)

func userIDs(users []model.UserIPSummary) []int64 {
	ids := make([]int64, len(users))
	for i, u := range users {
		ids[i] = u.UserID
	}
	return ids
}

func TestCrossProvinceDetection(t *testing.T) {
	geo := geoip.Load(t.TempDir()) // embedded IPv4 database only
	now := time.Now().UTC()
	pair := func(uid int64, ip string, requests int64) model.UserIPPair {
		return model.UserIPPair{UserID: uid, UserIP: ip, Requests: requests, FirstSeen: now.Add(-time.Hour), LastSeen: now.Add(-time.Duration(uid) * time.Minute)}
	}
	snap := BuildUserIPSnapshot([]model.UserIPPair{
		pair(1, ipBeijing, 3), pair(1, ipGuangdong, 10), // two provinces
		pair(2, ipGuangdong, 50), pair(2, ipPrivate, 5), // a private IP is not a region
		pair(3, ipBeijing, 4), pair(3, ipUS, 1), // an overseas IP is not a province
		pair(4, ipBeijing, 7), pair(4, ipV6, 9), // IPv6 cannot be located without its database
		pair(5, ipGuangdong, 2), pair(5, ipGuangdong2, 6), // two IPs, same province
		pair(6, ipGuangdong, 1), pair(6, ipHongKong, 1), // nor is a Hong Kong IP
	}, geo)

	byID := map[int64]model.UserIPSummary{}
	for _, u := range snap.Users() {
		byID[u.UserID] = u
	}
	for uid, want := range map[int64]bool{1: true, 2: false, 3: false, 4: false, 5: false, 6: false} {
		if byID[uid].CrossProvince != want {
			t.Errorf("uid %d cross_province = %v, want %v (regions %+v)", uid, byID[uid].CrossProvince, want, byID[uid].Regions)
		}
	}
	if snap.CrossUsers() != 1 || snap.UnlocatedIPv6() != 1 {
		t.Errorf("cross users %d, unlocated IPv6 %d", snap.CrossUsers(), snap.UnlocatedIPv6())
	}

	u1 := byID[1]
	if got := fmt.Sprint(u1.Regions); got != "[{广东 10 1} {北京 3 1}]" {
		t.Errorf("uid 1 regions not ordered by requests: %s", got)
	}
	if u1.IPs[0].IP != ipGuangdong || u1.IPs[0].Location != "广东省 深圳市" || u1.Requests != 13 || u1.IPCount != 2 {
		t.Errorf("uid 1 summary wrong: %+v", u1)
	}
	if u2 := byID[2]; u2.IPCount != 2 || u2.RegionCount != 1 || u2.IPs[1].Kind != geoip.KindReserved || u2.IPs[1].Region != "" {
		t.Errorf("uid 2 private IP handled wrong: %+v", u2)
	}
	if u3 := byID[3]; u3.IPCount != 2 || u3.RegionCount != 1 || u3.IPs[1].Kind != geoip.KindOverseas || u3.IPs[1].Location != "美国 California" {
		t.Errorf("uid 3 overseas IP handled wrong: %+v", u3)
	}
	if u6 := byID[6]; u6.RegionCount != 1 || u6.Regions[0].Region != "广东" {
		t.Errorf("uid 6 Hong Kong IP counted as a province: %+v", u6.Regions)
	}
	if u5 := byID[5]; u5.RegionCount != 1 || u5.Regions[0].IPs != 2 || u5.Regions[0].Requests != 8 {
		t.Errorf("uid 5 same-province IPs not merged: %+v", u5.Regions)
	}

	// Default order: most regions first, then requests.
	if got := userIDs(FilterUserIPs(snap.Users(), UserIPQuery{})); !slices.Equal(got, []int64{1, 2, 4, 5, 3, 6}) {
		t.Errorf("default order %v", got)
	}
	if got := userIDs(FilterUserIPs(snap.Users(), UserIPQuery{CrossOnly: true})); !slices.Equal(got, []int64{1}) {
		t.Errorf("cross only %v", got)
	}
	if got := userIDs(FilterUserIPs(snap.Users(), UserIPQuery{Region: "北京", SortBy: "user_id"})); !slices.Equal(got, []int64{1, 3, 4}) {
		t.Errorf("region filter %v", got)
	}
	if got := userIDs(FilterUserIPs(snap.Users(), UserIPQuery{SortBy: "requests"})); !slices.Equal(got, []int64{2, 4, 1, 5, 3, 6}) {
		t.Errorf("by requests %v", got)
	}
	if got := userIDs(FilterUserIPs(snap.Users(), UserIPQuery{SortBy: "last_seen"})); !slices.Equal(got, []int64{1, 2, 3, 4, 5, 6}) {
		t.Errorf("by last seen %v", got)
	}
	uid := int64(3)
	if got := userIDs(FilterUserIPs(snap.Users(), UserIPQuery{UserID: &uid})); !slices.Equal(got, []int64{3}) {
		t.Errorf("uid filter %v", got)
	}
}

func TestIPListIsCappedButCounted(t *testing.T) {
	geo := geoip.Load(t.TempDir())
	var pairs []model.UserIPPair
	for i := range maxIPsPerUser + 20 {
		pairs = append(pairs, model.UserIPPair{UserID: 9, UserIP: fmt.Sprintf("113.92.%d.%d", i/200, 1+i%200), Requests: int64(i + 1)})
	}
	u := BuildUserIPSnapshot(pairs, geo).Users()[0]
	if u.IPCount != maxIPsPerUser+20 || len(u.IPs) != maxIPsPerUser || u.IPs[0].Requests != int64(maxIPsPerUser+20) {
		t.Fatalf("ip_count %d, listed %d, top requests %d", u.IPCount, len(u.IPs), u.IPs[0].Requests)
	}
}

func TestCSVTextNeutralisesFormulas(t *testing.T) {
	for in, want := range map[string]string{
		"www.example.com":   "www.example.com",
		"203.0.113.7":       "203.0.113.7",
		"":                  "",
		"=HYPERLINK(\"x\")": "'=HYPERLINK(\"x\")",
		"+1+1":              "'+1+1",
		"-cmd":              "'-cmd",
		"@SUM(A1)":          "'@SUM(A1)",
		"\tx":               "'\tx",
	} {
		if got := csvText(in); got != want {
			t.Errorf("csvText(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCrossProvinceConfirmedByBothDatabases(t *testing.T) {
	const ipHubei, ipXinjiang = "202.103.24.68", "222.82.0.1"
	geo := geoip.Load(t.TempDir())
	// What the second database says. It falls back to 北京 for IPs it cannot place.
	second := map[string]string{ipGuangdong: "广东", ipGuangdong2: "广东", ipBeijing: "北京", ipHubei: "湖南", ipXinjiang: "北京"}
	geo.UseAltSource("test-db", "北京", func(addr netip.Addr) string { return second[addr.String()] })

	pair := func(uid int64, ip string) model.UserIPPair {
		return model.UserIPPair{UserID: uid, UserIP: ip, Requests: 1}
	}
	snap := BuildUserIPSnapshot([]model.UserIPPair{
		pair(1, ipGuangdong), pair(1, ipBeijing), // both provinces confirmed
		pair(2, ipGuangdong), pair(2, ipHubei), // 湖北 is disputed (second says 湖南)
		pair(3, ipGuangdong), pair(3, ipXinjiang), // second database only has its fallback for the 新疆 IP
		pair(4, ipGuangdong), pair(4, ipGuangdong2), // one province
		pair(5, ipGuangdong), pair(5, ipUS), // overseas IPs take no part
	}, geo)

	byID := map[int64]model.UserIPSummary{}
	for _, u := range snap.Users() {
		byID[u.UserID] = u
	}
	for uid, want := range map[int64][2]bool{1: {true, true}, 2: {true, false}, 3: {true, false}, 4: {false, false}, 5: {false, false}} {
		if u := byID[uid]; u.CrossProvince != want[0] || u.CrossConfirmed != want[1] {
			t.Errorf("uid %d: cross %v confirmed %v, want %v %v", uid, u.CrossProvince, u.CrossConfirmed, want[0], want[1])
		}
	}
	checks := map[string]string{}
	for _, u := range snap.Users() {
		for _, ip := range u.IPs {
			checks[ip.IP] = ip.Check + "/" + ip.AltRegion
		}
	}
	for ip, want := range map[string]string{ipGuangdong: "confirmed/广东", ipBeijing: "confirmed/北京", ipHubei: "conflict/湖南", ipXinjiang: "unverified/北京", ipUS: "/"} {
		if checks[ip] != want {
			t.Errorf("%s: %q, want %q", ip, checks[ip], want)
		}
	}
	// 9 mainland records; the 新疆 one is not comparable, the 湖北 one disagrees.
	if snap.comparedIPs != 8 || snap.agreedIPs != 7 || snap.crossConfirmed != 1 || snap.CrossUsers() != 3 {
		t.Errorf("totals: compared %d agreed %d confirmed users %d cross users %d", snap.comparedIPs, snap.agreedIPs, snap.crossConfirmed, snap.CrossUsers())
	}
	if got := userIDs(FilterUserIPs(snap.Users(), UserIPQuery{ConfirmedOnly: true})); !slices.Equal(got, []int64{1}) {
		t.Errorf("confirmed only %v", got)
	}

	// Without a second database nothing is confirmed and nothing is disputed.
	plain := BuildUserIPSnapshot([]model.UserIPPair{pair(1, ipGuangdong), pair(1, ipBeijing)}, geoip.Load(t.TempDir()))
	if u := plain.Users()[0]; !u.CrossProvince || u.CrossConfirmed || u.IPs[0].Check != "" || plain.comparedIPs != 0 {
		t.Errorf("results without a second database: %+v", u)
	}
}
