package geoip

import (
	"log"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/oschwald/maxminddb-golang/v2"
)

// A second, independent location database is used only to cross-check the province
// the main database (ip2region) reports. Any city database in MaxMind's .mmdb format
// works; the files are looked for in the data directory in this order:
//
//	data/GeoLite2-City.mmdb     MaxMind GeoLite2 (needs a MaxMind account to download)
//	data/dbip-city-lite.mmdb    DB-IP City Lite (free download, CC BY 4.0)
//
// They are far too large to embed (DB-IP is about 125 MB), so the cross-check is
// simply off until one of them is present.
var secondaryFiles = []string{"GeoLite2-City.mmdb", "dbip-city-lite.mmdb"}

// Outcome of comparing the two databases for one IP.
const (
	CheckConfirmed  = "confirmed"  // both name the same mainland province
	CheckConflict   = "conflict"   // they name different mainland provinces
	CheckUnverified = "unverified" // the second database has nothing usable to say
)

// provinceByEnglishName maps the subdivision names used by .mmdb city databases.
var provinceByEnglishName = map[string]string{
	"beijing": "北京", "tianjin": "天津", "hebei": "河北", "shanxi": "山西", "inner mongolia": "内蒙古",
	"liaoning": "辽宁", "jilin": "吉林", "heilongjiang": "黑龙江", "shanghai": "上海", "jiangsu": "江苏",
	"zhejiang": "浙江", "anhui": "安徽", "fujian": "福建", "jiangxi": "江西", "shandong": "山东",
	"henan": "河南", "hubei": "湖北", "hunan": "湖南", "guangdong": "广东", "guangxi": "广西",
	"hainan": "海南", "chongqing": "重庆", "sichuan": "四川", "guizhou": "贵州", "yunnan": "云南",
	"tibet": "西藏", "xizang": "西藏", "shaanxi": "陕西", "gansu": "甘肃", "qinghai": "青海",
	"ningxia": "宁夏", "xinjiang": "新疆",
}

// provinceByISOCode maps ISO 3166-2:CN codes, which GeoLite2 carries.
var provinceByISOCode = map[string]string{
	"BJ": "北京", "TJ": "天津", "HE": "河北", "SX": "山西", "NM": "内蒙古", "LN": "辽宁", "JL": "吉林", "HL": "黑龙江",
	"SH": "上海", "JS": "江苏", "ZJ": "浙江", "AH": "安徽", "FJ": "福建", "JX": "江西", "SD": "山东", "HA": "河南",
	"HB": "湖北", "HN": "湖南", "GD": "广东", "GX": "广西", "HI": "海南", "CQ": "重庆", "SC": "四川", "GZ": "贵州",
	"YN": "云南", "XZ": "西藏", "SN": "陕西", "GS": "甘肃", "QH": "青海", "NX": "宁夏", "XJ": "新疆",
}

func provinceFromSubdivision(isoCode, englishName string) string {
	if p, ok := provinceByISOCode[strings.ToUpper(isoCode)]; ok {
		return p
	}
	name := strings.ToLower(strings.TrimSpace(englishName))
	for _, suffix := range []string{" autonomous region", " province", " municipality", " zhuang", " uygur", " uyghur", " hui", " sheng", " shi"} {
		name = strings.TrimSuffix(name, suffix)
	}
	return provinceByEnglishName[strings.TrimSpace(name)]
}

// altSource is the second opinion on which mainland province an IP is in: the short
// province name, or "" when the IP is elsewhere or unknown to it.
type altSource interface {
	province(addr netip.Addr) string
	// fallbackProvince is where this source puts Chinese IPs it cannot locate, if it
	// does that. DB-IP answers Beijing for all of them, so "Beijing" from it carries
	// no information and must not count as a contradiction.
	fallbackProvince() string
}

type secondaryDB struct {
	reader   *maxminddb.Reader
	name     string
	built    time.Time
	fallback string
}

func (d *secondaryDB) fallbackProvince() string { return d.fallback }

// altFunc adapts a plain function, for tests and for other sources.
type altFunc struct {
	lookup   func(netip.Addr) string
	fallback string
}

func (a altFunc) province(addr netip.Addr) string { return a.lookup(addr) }
func (a altFunc) fallbackProvince() string        { return a.fallback }

// UseAltSource makes lookup the second database of r. fallbackProvince is the
// province that source answers when it cannot locate an IP ("" if it has none).
func (r *Resolver) UseAltSource(name, fallbackProvince string, lookup func(netip.Addr) string) {
	r.alt = altFunc{lookup: lookup, fallback: fallbackProvince}
	r.status.Alt, r.status.AltName, r.status.AltSource, r.status.AltBuilt = true, name, "", ""
}

type mmdbCityRecord struct {
	Country struct {
		ISOCode string `maxminddb:"iso_code"`
	} `maxminddb:"country"`
	Subdivisions []struct {
		ISOCode string            `maxminddb:"iso_code"`
		Names   map[string]string `maxminddb:"names"`
	} `maxminddb:"subdivisions"`
}

func openSecondary(dataDir string) (*secondaryDB, string) {
	for _, file := range secondaryFiles {
		path := filepath.Join(dataDir, file)
		if _, err := os.Stat(path); err != nil {
			continue
		}
		reader, err := maxminddb.Open(path)
		if err != nil {
			log.Printf("[警告] 第二 IP 归属地库 %s 打开失败，已忽略: %v", path, err)
			continue
		}
		db := &secondaryDB{reader: reader, name: reader.Metadata.DatabaseType, built: time.Unix(int64(reader.Metadata.BuildEpoch), 0)}
		if strings.HasPrefix(strings.ToUpper(db.name), "DBIP") {
			db.fallback = "北京"
		}
		return db, path
	}
	return nil, ""
}

func (d *secondaryDB) province(addr netip.Addr) string {
	var rec mmdbCityRecord
	if err := d.reader.Lookup(addr).Decode(&rec); err != nil || rec.Country.ISOCode != "CN" || len(rec.Subdivisions) == 0 {
		return ""
	}
	sub := rec.Subdivisions[0]
	return provinceFromSubdivision(sub.ISOCode, sub.Names["en"])
}

// compareProvinces says how far the second database supports the province the main
// database reported. primary must not be empty.
func compareProvinces(primary, alt, fallbackProvince string) string {
	switch {
	case alt == "":
		return CheckUnverified
	case alt == primary:
		return CheckConfirmed
	case alt == fallbackProvince:
		// The second database fell back to its default: not evidence either way.
		return CheckUnverified
	default:
		return CheckConflict
	}
}

// CrossCheck compares the two databases for an IP whose main-database location is loc.
// It returns the second database's province and the outcome; both are "" when no
// second database is loaded or the main database did not place the IP in a mainland
// province (there is then nothing to confirm).
func (r *Resolver) CrossCheck(ip string, loc Location) (altProvince, check string) {
	if r.alt == nil {
		return "", ""
	}
	addr, err := netip.ParseAddr(strings.TrimSpace(ip))
	if err != nil {
		return "", ""
	}
	alt := r.alt.province(addr.Unmap().WithZone(""))
	primary := loc.Region()
	if primary == "" {
		return alt, ""
	}
	return alt, compareProvinces(primary, alt, r.alt.fallbackProvince())
}
