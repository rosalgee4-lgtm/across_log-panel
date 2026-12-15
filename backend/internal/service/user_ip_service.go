package service

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"sync"
	"time"

	"access-log-analytics/internal/geoip"
	"access-log-analytics/internal/model"
	"access-log-analytics/internal/repository"
	"access-log-analytics/internal/utils"
)

const (
	// maxUserIPPairs caps the (UID, IP) combinations read for one time range.
	maxUserIPPairs = 1_000_000
	// maxIPsPerUser caps the IP list returned per user; ip_count still has the real number.
	maxIPsPerUser = 100
	// userIPCacheTTL lets paging, sorting and filtering reuse one scan.
	userIPCacheTTL = 60 * time.Second
)

// UserIPQuery selects a page of the user IP location list.
type UserIPQuery struct {
	StartTime, EndTime, Preset string
	CrossOnly                  bool   // only users spanning two or more provinces
	ConfirmedOnly              bool   // only users whose cross-province status both IP databases confirm
	UserID                     *int64 // only this UID
	Region                     string // only users seen in this province
	SortBy                     string // "regions" (default), "ips", "requests", "last_seen", "user_id"
	Page, PageSize             int
}

// userIPSnapshot is the full per-user aggregation for one time range.
type userIPSnapshot struct {
	users          []model.UserIPSummary
	crossUsers     int
	crossConfirmed int
	comparedIPs    int
	agreedIPs      int
	unlocatedIPv6  int
	truncated      bool
	regions        []string
	builtAt        time.Time
}

// UserIPService lists which client IPs each UID used and where those IPs are,
// and marks the users whose IPs fall in more than one mainland province.
type UserIPService struct {
	repo      *repository.AccessLogRepository
	auditRepo *repository.AuditRepository
	geo       *geoip.Resolver

	mu    sync.Mutex
	cache map[string]*userIPSnapshot
}

func NewUserIPService() *UserIPService {
	return &UserIPService{
		repo:      repository.NewAccessLogRepository(),
		auditRepo: repository.GetAuditRepo(),
		geo:       geoip.Default(),
		cache:     make(map[string]*userIPSnapshot),
	}
}

// Query returns one page of users with their IPs and locations.
func (s *UserIPService) Query(ctx context.Context, q UserIPQuery, username, clientIP string) (*model.UserIPResponse, error) {
	start := time.Now()
	snap, err := s.snapshot(ctx, q)
	if err != nil {
		return nil, err
	}

	users := FilterUserIPs(snap.users, q)
	page, pageSize := q.Page, q.PageSize
	if page < 1 {
		page = 1
	}
	if pageSize <= 0 {
		pageSize = 50
	}
	from := min((page-1)*pageSize, len(users))
	to := min(from+pageSize, len(users))

	st := s.geo.Status()
	resp := &model.UserIPResponse{
		Total:               len(users),
		TotalUsers:          len(snap.users),
		CrossUsers:          snap.crossUsers,
		CrossConfirmedUsers: snap.crossConfirmed,
		ComparedIPs:         snap.comparedIPs,
		AgreedIPs:           snap.agreedIPs,
		UnlocatedIPv6:       snap.unlocatedIPv6,
		Truncated:           snap.truncated,
		Regions:             snap.regions,
		IPDatabase:          model.IPDatabaseStatus{V4: st.V4, V6: st.V6, V4Source: st.V4Source, V6Source: st.V6Source, Alt: st.Alt, AltName: st.AltName, AltBuilt: st.AltBuilt},
		Page:                page,
		PageSize:            pageSize,
		Data:                users[from:to],
		CostMs:              time.Since(start).Milliseconds(),
	}

	target := "全部用户"
	if q.UserID != nil {
		target = fmt.Sprintf("UID: %d", *q.UserID)
	}
	s.auditRepo.Record(username, clientIP, "QUERY_USER_IPS", target,
		fmt.Sprintf("users=%d, cross=%d, page=%d", resp.Total, resp.CrossUsers, page), resp.CostMs)
	return resp, nil
}

// snapshot returns the aggregation for the query's time range, scanning ClickHouse
// only when no fresh one is cached.
func (s *UserIPService) snapshot(ctx context.Context, q UserIPQuery) (*userIPSnapshot, error) {
	key := q.Preset + "|" + q.StartTime + "|" + q.EndTime

	s.mu.Lock()
	for k, v := range s.cache {
		if time.Since(v.builtAt) > userIPCacheTTL {
			delete(s.cache, k)
		}
	}
	snap := s.cache[key]
	s.mu.Unlock()
	if snap != nil {
		return snap, nil
	}

	startUTC, endUTC, err := ResolveTimeRange(q.StartTime, q.EndTime, q.Preset)
	if err != nil {
		return nil, err
	}
	pairs := make([]model.UserIPPair, 0, 1024)
	err = s.repo.StreamUserIPPairs(ctx, startUTC, endUTC, maxUserIPPairs+1, func(p model.UserIPPair) error {
		pairs = append(pairs, p)
		return nil
	})
	if err != nil {
		return nil, err
	}
	truncated := len(pairs) > maxUserIPPairs
	if truncated {
		pairs = pairs[:maxUserIPPairs]
	}

	snap = BuildUserIPSnapshot(pairs, s.geo)
	snap.truncated = truncated

	s.mu.Lock()
	s.cache[key] = snap
	s.mu.Unlock()
	return snap, nil
}

// BuildUserIPSnapshot groups (UID, IP) pairs by user, locates every IP and decides
// who spans provinces. A user is cross-province when their IPs fall in two or more
// mainland provinces. Every other IP (overseas, Hong Kong / Macau / Taiwan, private,
// unknown, or IPv6 without an IPv6 database) is listed but never counts.
func BuildUserIPSnapshot(pairs []model.UserIPPair, geo *geoip.Resolver) *userIPSnapshot {
	v6Loaded := geo.Status().V6
	byUser := make(map[int64]*model.UserIPSummary)
	regionIndex := make(map[int64]map[string]int)
	confirmedRegions := make(map[int64]map[string]struct{}) // provinces both databases agree on, per user
	allRegions := make(map[string]struct{})
	snap := &userIPSnapshot{builtAt: time.Now()}

	for _, p := range pairs {
		loc := geo.Lookup(p.UserIP)
		if loc.Kind == geoip.KindUnknown && !v6Loaded && geoip.IsIPv6(p.UserIP) {
			snap.unlocatedIPv6++
		}

		u := byUser[p.UserID]
		if u == nil {
			u = &model.UserIPSummary{UserID: p.UserID}
			byUser[p.UserID] = u
			regionIndex[p.UserID] = make(map[string]int)
		}
		u.Requests += p.Requests
		if p.LastSeen.After(u.LastSeenAt) {
			u.LastSeenAt = p.LastSeen
		}
		region := loc.Region()
		altRegion, check := geo.CrossCheck(p.UserIP, loc)
		switch check {
		case geoip.CheckConfirmed:
			snap.comparedIPs++
			snap.agreedIPs++
			if confirmedRegions[p.UserID] == nil {
				confirmedRegions[p.UserID] = make(map[string]struct{})
			}
			confirmedRegions[p.UserID][region] = struct{}{}
		case geoip.CheckConflict:
			snap.comparedIPs++
		}
		u.IPs = append(u.IPs, model.UserIPItem{
			IP: p.UserIP, Kind: loc.Kind, Region: region, Location: loc.Label(), ISP: loc.Owner(),
			AltRegion: altRegion, Check: check,
			Requests:  p.Requests,
			FirstSeen: utils.FormatToShanghai(p.FirstSeen),
			LastSeen:  utils.FormatToShanghai(p.LastSeen),
		})
		if region == "" {
			continue
		}
		allRegions[region] = struct{}{}
		idx, ok := regionIndex[p.UserID][region]
		if !ok {
			idx = len(u.Regions)
			regionIndex[p.UserID][region] = idx
			u.Regions = append(u.Regions, model.UserRegionStat{Region: region})
		}
		u.Regions[idx].Requests += p.Requests
		u.Regions[idx].IPs++
	}

	snap.users = make([]model.UserIPSummary, 0, len(byUser))
	for _, u := range byUser {
		slices.SortFunc(u.IPs, func(a, b model.UserIPItem) int {
			return cmp.Or(cmp.Compare(b.Requests, a.Requests), cmp.Compare(a.IP, b.IP))
		})
		u.IPCount = len(u.IPs)
		if len(u.IPs) > maxIPsPerUser {
			u.IPs = u.IPs[:maxIPsPerUser]
		}
		slices.SortFunc(u.Regions, func(a, b model.UserRegionStat) int {
			return cmp.Or(cmp.Compare(b.Requests, a.Requests), cmp.Compare(a.Region, b.Region))
		})
		if u.Regions == nil {
			u.Regions = []model.UserRegionStat{}
		}
		u.RegionCount = len(u.Regions)
		u.CrossProvince = u.RegionCount >= 2
		u.CrossConfirmed = len(confirmedRegions[u.UserID]) >= 2
		if u.CrossConfirmed {
			snap.crossConfirmed++
		}
		u.LastSeen = utils.FormatToShanghai(u.LastSeenAt)
		if u.CrossProvince {
			snap.crossUsers++
		}
		snap.users = append(snap.users, *u)
	}

	snap.regions = make([]string, 0, len(allRegions))
	for r := range allRegions {
		snap.regions = append(snap.regions, r)
	}
	slices.Sort(snap.regions)
	return snap
}

// Users exposes the aggregation result (for tests and other callers).
func (s *userIPSnapshot) Users() []model.UserIPSummary { return s.users }

// CrossUsers is the number of users spanning two or more regions.
func (s *userIPSnapshot) CrossUsers() int { return s.crossUsers }

// UnlocatedIPv6 counts IPv6 addresses skipped for lack of an IPv6 database.
func (s *userIPSnapshot) UnlocatedIPv6() int { return s.unlocatedIPv6 }

// FilterUserIPs applies the query's filters and ordering, returning a new slice.
func FilterUserIPs(users []model.UserIPSummary, q UserIPQuery) []model.UserIPSummary {
	out := make([]model.UserIPSummary, 0, len(users))
	for _, u := range users {
		if q.CrossOnly && !u.CrossProvince {
			continue
		}
		if q.ConfirmedOnly && !u.CrossConfirmed {
			continue
		}
		if q.UserID != nil && u.UserID != *q.UserID {
			continue
		}
		if q.Region != "" && !slices.ContainsFunc(u.Regions, func(r model.UserRegionStat) bool { return r.Region == q.Region }) {
			continue
		}
		out = append(out, u)
	}

	// Ties always fall back to requests, then UID, so paging is stable.
	primary := func(a, b model.UserIPSummary) int { return cmp.Compare(b.RegionCount, a.RegionCount) }
	switch q.SortBy {
	case "ips":
		primary = func(a, b model.UserIPSummary) int { return cmp.Compare(b.IPCount, a.IPCount) }
	case "requests":
		primary = func(a, b model.UserIPSummary) int { return 0 }
	case "last_seen":
		primary = func(a, b model.UserIPSummary) int { return b.LastSeenAt.Compare(a.LastSeenAt) }
	case "user_id":
		primary = func(a, b model.UserIPSummary) int { return cmp.Compare(a.UserID, b.UserID) }
	}
	slices.SortFunc(out, func(a, b model.UserIPSummary) int {
		return cmp.Or(primary(a, b), cmp.Compare(b.Requests, a.Requests), cmp.Compare(a.UserID, b.UserID))
	})
	return out
}
