package mcpserver

import (
	"encoding/json"
	"strings"
	"testing"

	"access-log-analytics/internal/model"
)

func TestUserIPLocationsOutput(t *testing.T) {
	resp := &model.UserIPResponse{
		Total: 1, TotalUsers: 40, CrossUsers: 7, UnlocatedIPv6: 2, Page: 1, PageSize: 20,
		Data: []model.UserIPSummary{{
			UserID: 10001, Requests: 30, IPCount: 3, RegionCount: 2, CrossProvince: true, LastSeen: "2026-12-15 12:00:00",
			Regions: []model.UserRegionStat{{Region: "广东", Requests: 20, IPs: 1}, {Region: "北京", Requests: 9, IPs: 1}},
			IPs: []model.UserIPItem{
				{IP: "113.92.157.29", Kind: "cn", Region: "广东", Location: "广东省 深圳市", ISP: "电信", Requests: 20},
				{IP: "36.112.0.1", Kind: "cn", Region: "北京", Location: "北京市", ISP: "电信", Requests: 9},
				{IP: "8.8.8.8", Kind: "overseas", Location: "United States California", Requests: 1},
			},
		}},
	}

	out := userIPLocationsOut(RangeOut{Timezone: "Asia/Shanghai (UTC+8)"}, resp, 2)
	if out.TotalUsers != 40 || out.CrossUsers != 7 || out.MatchedUsers != 1 || out.UnlocatedIPv6 != 2 {
		t.Fatalf("counters lost: %+v", out)
	}
	u := out.Users[0]
	if !u.CrossProvince || u.IPCount != 3 || len(u.IPs) != 2 {
		t.Fatalf("IP list must be capped while ip_count keeps the real number: count %d, listed %d", u.IPCount, len(u.IPs))
	}
	if len(u.Provinces) != 2 || u.Provinces[0] != (UserProvinceOut{Province: "广东", IPs: 1, Requests: 20}) {
		t.Fatalf("provinces wrong: %+v", u.Provinces)
	}
	if u.IPs[0].Province != "广东" || u.IPs[0].Location != "广东省 深圳市" || u.IPs[0].ISP != "电信" {
		t.Fatalf("IP entry wrong: %+v", u.IPs[0])
	}

	// The cap must not cut into the shared slice of the cached response.
	if len(resp.Data[0].IPs) != 3 {
		t.Fatal("capping modified the service response")
	}

	// Empty results serialize as arrays, and the internal "region" naming does not leak.
	empty := userIPLocationsOut(RangeOut{}, &model.UserIPResponse{Data: []model.UserIPSummary{{UserID: 1}}}, 10)
	raw, _ := json.Marshal(empty)
	if s := string(raw); !strings.Contains(s, `"provinces":[]`) || !strings.Contains(s, `"ips":[]`) || strings.Contains(s, "region") {
		t.Fatalf("unexpected JSON shape: %s", s)
	}
	raw, _ = json.Marshal(userIPLocationsOut(RangeOut{}, &model.UserIPResponse{}, 10))
	if !strings.Contains(string(raw), `"users":[]`) {
		t.Fatalf("no users must be an empty array: %s", raw)
	}
}
