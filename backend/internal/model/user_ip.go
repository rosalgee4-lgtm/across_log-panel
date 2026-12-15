package model

import "time"

// UserIPPair is one (UID, client IP) combination seen in a time range.
type UserIPPair struct {
	UserID    int64
	UserIP    string
	Requests  int64
	FirstSeen time.Time
	LastSeen  time.Time
}

// UserIPItem is a client IP used by a UID, with its location from the IP database.
type UserIPItem struct {
	IP       string `json:"ip"`
	Kind     string `json:"kind"`     // "cn", "overseas", "reserved", "unknown"
	Region   string `json:"region"`   // mainland province (short); "" for everything else
	Location string `json:"location"` // display label, e.g. "广东省 深圳市"
	// Cross-check against the optional second IP database. AltRegion is the province
	// it reports ("" if none); Check is "confirmed", "conflict" or "unverified", and
	// "" when no second database is loaded or the IP is not in a mainland province.
	AltRegion string `json:"alt_region"`
	Check     string `json:"check"`
	ISP       string `json:"isp"`
	Requests  int64  `json:"requests"`
	FirstSeen string `json:"first_seen"`
	LastSeen  string `json:"last_seen"`
}

// UserRegionStat sums a UID's activity in one region.
type UserRegionStat struct {
	Region   string `json:"region"`
	Requests int64  `json:"requests"`
	IPs      int    `json:"ips"`
}

// UserIPSummary is one UID with the IPs it used and where they are.
type UserIPSummary struct {
	UserID        int64 `json:"user_id"`
	Requests      int64 `json:"requests"`
	IPCount       int   `json:"ip_count"`
	RegionCount   int   `json:"region_count"`
	CrossProvince bool  `json:"cross_province"` // IPs in two or more mainland provinces
	// CrossConfirmed: still in two or more provinces when only the IPs on which both
	// databases agree are counted. Always false without a second database.
	CrossConfirmed bool             `json:"cross_confirmed"`
	Regions        []UserRegionStat `json:"regions"` // by requests, descending
	IPs            []UserIPItem     `json:"ips"`     // by requests, descending; capped, see ip_count
	LastSeen       string           `json:"last_seen"`

	LastSeenAt time.Time `json:"-"`
}

// IPDatabaseStatus tells the page which location databases are available.
type IPDatabaseStatus struct {
	V4       bool   `json:"v4"`
	V6       bool   `json:"v6"`
	V4Source string `json:"v4_source"`
	V6Source string `json:"v6_source"`
	// The optional second database used for the province cross-check.
	Alt      bool   `json:"alt"`
	AltName  string `json:"alt_name"`
	AltBuilt string `json:"alt_built"`
}

// UserIPResponse is the paginated answer of the user IP location page.
type UserIPResponse struct {
	Total      int `json:"total"`       // users matching the filters
	TotalUsers int `json:"total_users"` // all users in the time range
	CrossUsers int `json:"cross_users"` // of which span two or more regions
	// Province cross-check totals; all zero when no second database is loaded.
	CrossConfirmedUsers int              `json:"cross_confirmed_users"` // cross-province users confirmed by both databases
	ComparedIPs         int              `json:"compared_ips"`          // (user, IP) records the second database had an opinion on
	AgreedIPs           int              `json:"agreed_ips"`            // of which both databases name the same province
	UnlocatedIPv6       int              `json:"unlocated_ipv6"`        // IPv6 addresses skipped because no IPv6 database is loaded
	Truncated           bool             `json:"truncated"`             // the (UID, IP) scan hit its cap; figures are partial
	Regions             []string         `json:"regions"`               // every region seen, for the filter
	IPDatabase          IPDatabaseStatus `json:"ip_database"`
	Page                int              `json:"page"`
	PageSize            int              `json:"page_size"`
	Data                []UserIPSummary  `json:"data"`
	CostMs              int64            `json:"cost_ms"`
}
