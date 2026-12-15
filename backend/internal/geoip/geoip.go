// Package geoip resolves client IPs to a location with the offline ip2region
// database. Nothing is sent to any online service.
//
// The IPv4 database is embedded in the binary. Files in the data directory take
// precedence, which is also how the (larger, optional) IPv6 database is provided:
//
//	data/ip2region_v4.xdb   optional, overrides the embedded copy
//	data/ip2region_v6.xdb   optional, enables IPv6 lookups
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

// Owner names who runs the network the IP belongs to, in the form people recognise:
// a cloud, CDN or platform brand (阿里云, 腾讯云, Cloudflare ...) when the database's
// operator field identifies one, otherwise that field as it is (电信, 联通, a company
// name). It is empty when the database has no operator for the IP.
func (l Location) Owner() string {
	if brand := ownerBrand(l.ISP); brand != "" {
		return brand
	}
	return l.ISP
}

// IsCloud reports whether Owner is a recognised cloud, CDN or platform brand rather
// than an access network.
func (l Location) IsCloud() bool { return ownerBrand(l.ISP) != "" }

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
	V4       bool   `json:"v4"`
	V6       bool   `json:"v6"`
	V4Source string `json:"v4_source"`
	V6Source string `json:"v6_source"`
}

// Resolver looks up locations and is safe for concurrent use. The searchers work on
// an in-memory copy of the database, but each Search call also writes a statistics
// counter on the searcher, so calls are serialized; a lookup takes about a microsecond.
type Resolver struct {
	mu     sync.Mutex
	v4, v6 *xdb.Searcher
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

	searcher := r.v4
	if addr.Is6() {
		searcher = r.v6
	}
	if searcher == nil {
		return unknown
	}
	r.mu.Lock()
	region, err := searcher.Search(addr.String())
	r.mu.Unlock()
	if err != nil || region == "" {
		return unknown
	}
	return parseRegion(region)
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
