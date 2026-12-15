// Package geoip resolves client IPs to a location with the offline ip2region
// database. Nothing is sent to any online service.
//
// The IPv4 database is embedded in the binary. Files in the data directory take
// precedence, which is also how the (larger, optional) IPv6 database is provided:
//
//	data/ip2region_v4.xdb   optional, overrides the embedded copy
//	data/ip2region_v6.xdb   optional, enables IPv6 lookups
//
// Who operates the network an IP belongs to comes from a second, also embedded,
// table that maps IP ranges to autonomous systems (see asn.go); a copy in the data
// directory (data/ip2asn-combined.tsv.gz) overrides it the same way.
package geoip

import (
	_ "embed"
	"log"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/lionsoul2014/ip2region/binding/golang/xdb"
)

//go:embed data/ip2region_v4.xdb
var embeddedV4 []byte

// Kind classifies a lookup result.
const (
	KindChina    = "cn"       // located in a mainland China province
	KindOverseas = "overseas" // located abroad, or in Hong Kong / Macau / Taiwan
	KindReserved = "reserved" // private / reserved range
	KindUnknown  = "unknown"  // not in the database, unparsable, or no database for this IP version
)

// Location is where an IP is registered according to the database.
type Location struct {
	Kind     string `json:"kind"`
	Country  string `json:"country"`
	Province string `json:"province"`
	City     string `json:"city"`
	ISP      string `json:"isp"`
	// The autonomous system announcing the IP, 0 / "" when unknown.
	ASN    uint32 `json:"asn"`
	ASName string `json:"as_name"`
}

// Region is the unit used to decide whether a user spans provinces: the mainland
// province. It is empty for everything else (overseas, Hong Kong / Macau / Taiwan,
// private ranges, unknown), so those IPs never count towards a province.
func (l Location) Region() string {
	if l.Kind == KindChina {
		return ShortProvince(l.Province)
	}
	return ""
}

// Label is the human-readable place name.
func (l Location) Label() string {
	switch l.Kind {
	case KindChina:
		if l.City == "" || l.City == l.Province {
			return l.Province
		}
		return l.Province + " " + l.City
	case KindOverseas:
		if l.Country == "中国" { // Hong Kong / Macau / Taiwan
			return l.Province
		}
		country := CountryName(l.Country)
		if l.Province == "" || l.Province == l.Country {
			return country
		}
		return country + " " + l.Province
	case KindReserved:
		return "内网 / 保留地址"
	}
	return "未知"
}

// brand finds the well-known network the IP belongs to: by AS number first, then by
// the AS description, then by the location database's operator field.
func (l Location) brand() (brand, bool) {
	if b, ok := brandByASN[l.ASN]; ok {
		return b, true
	}
	if b, ok := findBrand(l.ASName); ok {
		return b, true
	}
	return findBrand(l.ISP)
}

// Owner names who runs the network the IP belongs to, in the form people recognise:
// a brand (阿里云, 腾讯云, Cloudflare, 电信 ...) when it is a known network, otherwise
// the location database's operator field, otherwise the organisation registered for
// the AS. It is empty only when neither source knows the IP.
func (l Location) Owner() string {
	if b, ok := l.brand(); ok {
		return b.name
	}
	if l.ISP != "" {
		return l.ISP
	}
	return orgName(l.ASName)
}

// IsCloud reports whether the IP belongs to a recognised cloud, CDN or platform
// rather than an access network.
func (l Location) IsCloud() bool {
	b, ok := l.brand()
	return ok && b.cloud
}

// ShortProvince drops the administrative suffix: 广东省 -> 广东, 北京市 -> 北京.
// Autonomous regions already come short from the database.
func ShortProvince(p string) string {
	for _, suffix := range []string{"省", "市"} {
		if s, ok := strings.CutSuffix(p, suffix); ok && s != "" {
			return s
		}
	}
	return p
}

// Status reports which databases are loaded.
type Status struct {
	V4        bool   `json:"v4"`
	V6        bool   `json:"v6"`
	V4Source  string `json:"v4_source"`
	V6Source  string `json:"v6_source"`
	ASN       bool   `json:"asn"`
	ASNSource string `json:"asn_source"`
	// The optional second location database used to cross-check provinces.
	Alt       bool   `json:"alt"`
	AltName   string `json:"alt_name"`   // e.g. "DBIP-City-Lite", "GeoLite2-City"
	AltSource string `json:"alt_source"` // file it was loaded from
	AltBuilt  string `json:"alt_built"`  // build date of that file, YYYY-MM-DD
}

// Resolver looks up locations and is safe for concurrent use. The searchers work on
// an in-memory copy of the database, but each Search call also writes a statistics
// counter on the searcher, so calls are serialized; a lookup takes about a microsecond.
type Resolver struct {
	mu     sync.Mutex
	v4, v6 *xdb.Searcher
	asn    *asnTable
	alt    altSource
	status Status
}

var (
	defaultResolver *Resolver
	defaultOnce     sync.Once
)

// Default returns the process-wide resolver, loading the databases on first use.
func Default() *Resolver {
	defaultOnce.Do(func() { defaultResolver = Load("data") })
	return defaultResolver
}

// Load builds a resolver, preferring database files found in dataDir.
func Load(dataDir string) *Resolver {
	r := &Resolver{}

	v4Path := filepath.Join(dataDir, "ip2region_v4.xdb")
	if s := openFile(xdb.IPv4, v4Path); s != nil {
		r.v4, r.status.V4, r.status.V4Source = s, true, v4Path
	} else if s, err := xdb.NewWithBuffer(xdb.IPv4, embeddedV4); err == nil {
		r.v4, r.status.V4, r.status.V4Source = s, true, "内置"
	} else {
		log.Printf("[警告] 内置 IPv4 归属地库加载失败: %v", err)
	}

	v6Path := filepath.Join(dataDir, "ip2region_v6.xdb")
	if s := openFile(xdb.IPv6, v6Path); s != nil {
		r.v6, r.status.V6, r.status.V6Source = s, true, v6Path
	}

	if t, source, err := openASNTable(dataDir); err == nil {
		r.asn, r.status.ASN, r.status.ASNSource = t, true, source
	} else {
		log.Printf("[警告] IP 所属网络（ASN）数据加载失败: %v", err)
	}

	if db, source := openSecondary(dataDir); db != nil {
		r.alt = db
		r.status.Alt, r.status.AltName, r.status.AltSource = true, db.name, source
		r.status.AltBuilt = db.built.UTC().Format("2006-01-02")
	}
	return r
}

func openFile(version *xdb.Version, path string) *xdb.Searcher {
	if _, err := os.Stat(path); err != nil {
		return nil
	}
	if err := xdb.VerifyFromFile(path); err != nil {
		log.Printf("[警告] IP 归属地库 %s 校验失败，已忽略: %v", path, err)
		return nil
	}
	buf, err := xdb.LoadContentFromFile(path)
	if err != nil {
		log.Printf("[警告] IP 归属地库 %s 读取失败，已忽略: %v", path, err)
		return nil
	}
	s, err := xdb.NewWithBuffer(version, buf)
	if err != nil {
		log.Printf("[警告] IP 归属地库 %s 加载失败，已忽略: %v", path, err)
		return nil
	}
	return s
}

// Status reports which databases are loaded.
func (r *Resolver) Status() Status { return r.status }

// IsIPv6 reports whether ip is an IPv6 address (IPv4-mapped addresses are IPv4).
func IsIPv6(ip string) bool {
	addr, err := netip.ParseAddr(strings.TrimSpace(ip))
	return err == nil && addr.Unmap().Is6()
}

// Lookup resolves one IP. It never fails: anything that cannot be located comes
// back as KindUnknown.
func (r *Resolver) Lookup(ip string) Location {
	unknown := Location{Kind: KindUnknown}
	addr, err := netip.ParseAddr(strings.TrimSpace(ip))
	if err != nil {
		return unknown
	}
	addr = addr.Unmap().WithZone("")

	loc := unknown
	searcher := r.v4
	if addr.Is6() {
		searcher = r.v6
	}
	if searcher != nil {
		r.mu.Lock()
		region, err := searcher.Search(addr.String())
		r.mu.Unlock()
		if err == nil && region != "" {
			loc = parseRegion(region)
		}
	}
	// Private and reserved ranges are not announced by anyone.
	if loc.Kind != KindReserved {
		loc.ASN, loc.ASName = r.asn.lookup(addr)
	}
	return loc
}

// outsideMainland lists the database's province names that are handled like
// overseas locations: shown, but never counted as a province.
var outsideMainland = map[string]bool{"香港特别行政区": true, "澳门特别行政区": true, "台湾省": true}

// parseRegion decodes the database format "国家|省份|城市|运营商|国家代码", where "0"
// stands for a missing field.
func parseRegion(region string) Location {
	fields := strings.Split(region, "|")
	field := func(i int) string {
		if i >= len(fields) || fields[i] == "0" {
			return ""
		}
		return fields[i]
	}
	loc := Location{Country: field(0), Province: field(1), City: field(2), ISP: field(3)}
	switch {
	case loc.Country == "":
		return Location{Kind: KindUnknown}
	case loc.Country == "Reserved":
		return Location{Kind: KindReserved}
	case loc.Country == "中国" && outsideMainland[loc.Province]:
		loc.Kind = KindOverseas
	case loc.Country == "中国" && loc.Province != "":
		loc.Kind = KindChina
	case loc.Country == "中国":
		return Location{Kind: KindUnknown, Country: loc.Country, ISP: loc.ISP}
	default:
		loc.Kind = KindOverseas
	}
	return loc
}
