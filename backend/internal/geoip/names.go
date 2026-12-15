package geoip

import (
	"strings"
	"unicode"
)

// The database names foreign countries in English. These are the ones that show up
// most; anything else is displayed as the database has it.
var countryNames = map[string]string{
	"United States": "美国", "Japan": "日本", "Singapore": "新加坡", "South Korea": "韩国", "Germany": "德国",
	"United Kingdom": "英国", "Netherlands": "荷兰", "France": "法国", "Canada": "加拿大", "Australia": "澳大利亚",
	"India": "印度", "Russia": "俄罗斯", "Malaysia": "马来西亚", "Thailand": "泰国", "Vietnam": "越南",
	"Indonesia": "印度尼西亚", "Philippines": "菲律宾", "Ireland": "爱尔兰", "Italy": "意大利", "Spain": "西班牙",
	"Sweden": "瑞典", "Switzerland": "瑞士", "Finland": "芬兰", "Poland": "波兰", "Brazil": "巴西",
	"United Arab Emirates": "阿联酋", "Türkiye": "土耳其", "Turkey": "土耳其", "South Africa": "南非", "Mexico": "墨西哥",
	"Ukraine": "乌克兰", "Belgium": "比利时", "Austria": "奥地利", "Norway": "挪威", "Denmark": "丹麦",
	"Israel": "以色列", "Saudi Arabia": "沙特阿拉伯", "Argentina": "阿根廷", "New Zealand": "新西兰", "Cambodia": "柬埔寨",
	"Romania": "罗马尼亚", "Czechia": "捷克", "Portugal": "葡萄牙", "Bulgaria": "保加利亚", "Luxembourg": "卢森堡",
}

// CountryName returns the Chinese name of a country when it is a common one.
func CountryName(country string) string {
	if zh, ok := countryNames[country]; ok {
		return zh
	}
	return country
}

// brand is the name people know a network by. cloud marks clouds, CDNs and
// platforms, as opposed to access networks such as 电信.
type brand struct {
	name  string
	cloud bool
}

// brandByASN covers the networks whose AS numbers are well known and stable. It is
// consulted first because an AS number cannot be confused the way a name can.
var brandByASN = func() map[uint32]brand {
	groups := []struct {
		b    brand
		asns []uint32
	}{
		{brand{"阿里云", true}, []uint32{37963, 45102, 45103, 45104, 134963}},
		{brand{"腾讯云", true}, []uint32{45090, 132203, 132591, 133478}},
		{brand{"华为云", true}, []uint32{55990, 136907}},
		{brand{"百度云", true}, []uint32{38365, 55967}},
		{brand{"UCloud", true}, []uint32{135377, 59077}},
		{brand{"亚马逊 AWS", true}, []uint32{16509, 14618, 8987}},
		{brand{"Google", true}, []uint32{15169, 396982, 19527, 43515}},
		{brand{"微软 Azure", true}, []uint32{8075, 8068, 8069, 12076}},
		{brand{"Cloudflare", true}, []uint32{13335, 209242}},
		{brand{"Akamai", true}, []uint32{20940, 16625, 21342}},
		{brand{"Akamai (Linode)", true}, []uint32{63949}},
		{brand{"Fastly", true}, []uint32{54113}},
		{brand{"Meta", true}, []uint32{32934, 63293}},
		{brand{"Apple", true}, []uint32{714, 6185}},
		{brand{"甲骨文云", true}, []uint32{31898}},
		{brand{"DigitalOcean", true}, []uint32{14061}},
		{brand{"Vultr", true}, []uint32{20473}},
		{brand{"Hetzner", true}, []uint32{24940}},
		{brand{"OVH", true}, []uint32{16276}},
		{brand{"Netflix", true}, []uint32{2906, 40027}},
		{brand{"Telegram", true}, []uint32{62041, 62014, 59930, 44907}},
		{brand{"X (Twitter)", true}, []uint32{13414}},
		{brand{"GitHub", true}, []uint32{36459}},
		{brand{"电信", false}, []uint32{4134, 4809, 4812}},
		{brand{"联通", false}, []uint32{4837, 9929, 4808}},
		{brand{"移动", false}, []uint32{9808, 56040, 56041, 56042, 56044, 56046, 56047, 56048, 24400, 58453}},
		{brand{"教育网", false}, []uint32{4538}},
	}
	m := make(map[uint32]brand)
	for _, g := range groups {
		for _, asn := range g.asns {
			m[asn] = g.b
		}
	}
	return m
}()

// brandByName recognises the same networks, and more, from a name: the AS registry
// description or the location database's operator field. A fragment must match whole
// words (so "ovh" does not match inside another word); CJK fragments match anywhere.
// Order matters: the first match wins.
var brandByName = []struct {
	fragment string
	b        brand
}{
	{"阿里", brand{"阿里云", true}}, {"alibaba", brand{"阿里云", true}}, {"aliyun", brand{"阿里云", true}}, {"taobao", brand{"阿里云", true}},
	{"腾讯", brand{"腾讯云", true}}, {"tencent", brand{"腾讯云", true}},
	{"华为", brand{"华为云", true}}, {"huawei", brand{"华为云", true}},
	{"百度", brand{"百度云", true}}, {"baidu", brand{"百度云", true}},
	{"京东", brand{"京东云", true}}, {"jingdong", brand{"京东云", true}},
	{"金山", brand{"金山云", true}}, {"kingsoft", brand{"金山云", true}}, {"ksyun", brand{"金山云", true}},
	{"ucloud", brand{"UCloud", true}}, {"优刻得", brand{"UCloud", true}}, {"七牛", brand{"七牛云", true}}, {"qiniu", brand{"七牛云", true}},
	{"网宿", brand{"网宿", true}}, {"wangsu", brand{"网宿", true}}, {"chinanetcenter", brand{"网宿", true}},
	{"字节", brand{"火山引擎", true}}, {"bytedance", brand{"火山引擎", true}}, {"byteplus", brand{"火山引擎", true}}, {"tiktok", brand{"TikTok", true}},
	{"amazon", brand{"亚马逊 AWS", true}}, {"google", brand{"Google", true}}, {"microsoft", brand{"微软 Azure", true}},
	{"cloudflare", brand{"Cloudflare", true}}, {"cloudflarenet", brand{"Cloudflare", true}},
	{"linode", brand{"Akamai (Linode)", true}}, {"akamai", brand{"Akamai", true}}, {"fastly", brand{"Fastly", true}},
	{"facebook", brand{"Meta", true}}, {"apple", brand{"Apple", true}}, {"oracle", brand{"甲骨文云", true}},
	{"digitalocean", brand{"DigitalOcean", true}}, {"vultr", brand{"Vultr", true}}, {"choopa", brand{"Vultr", true}},
	{"hetzner", brand{"Hetzner", true}}, {"ovh", brand{"OVH", true}}, {"netflix", brand{"Netflix", true}},
	{"telegram", brand{"Telegram", true}}, {"twitter", brand{"X (Twitter)", true}}, {"github", brand{"GitHub", true}},
	{"zenlayer", brand{"Zenlayer", true}}, {"leaseweb", brand{"Leaseweb", true}}, {"contabo", brand{"Contabo", true}},
	{"cdn77", brand{"CDN77", true}}, {"datacamp", brand{"CDN77", true}}, {"gcore", brand{"Gcore", true}},
	{"chinanet", brand{"电信", false}}, {"chinatelecom", brand{"电信", false}},
	{"china169", brand{"联通", false}}, {"unicom", brand{"联通", false}}, {"cncgroup", brand{"联通", false}},
	{"cmnet", brand{"移动", false}}, {"chinamobile", brand{"移动", false}}, {"cmi", brand{"移动", false}},
	{"cernet", brand{"教育网", false}},
	{"cogent", brand{"Cogent", false}}, {"lumen", brand{"Lumen", false}},
}

func isCJK(s string) bool {
	for _, r := range s {
		if unicode.Is(unicode.Han, r) {
			return true
		}
	}
	return false
}

// findBrand looks for a known network in a free-text name.
func findBrand(name string) (brand, bool) {
	if name == "" {
		return brand{}, false
	}
	lower := strings.ToLower(name)
	words := strings.FieldsFunc(lower, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	for _, entry := range brandByName {
		if isCJK(entry.fragment) {
			if strings.Contains(lower, entry.fragment) {
				return entry.b, true
			}
			continue
		}
		for _, w := range words {
			if w == entry.fragment {
				return entry.b, true
			}
		}
	}
	return brand{}, false
}

// orgName turns a registry description "NAME - Organisation" into the organisation,
// which is the part worth showing; without one, the AS name itself.
func orgName(description string) string {
	name := description
	if i := strings.Index(description, " - "); i >= 0 && strings.TrimSpace(description[i+3:]) != "" {
		name = strings.TrimSpace(description[i+3:])
	}
	if rest, ok := strings.CutPrefix(name, "AS"); ok { // e.g. "AS12876 Scaleway SAS"
		if digits := strings.TrimLeft(rest, "0123456789"); digits != rest && strings.HasPrefix(digits, " ") {
			name = strings.TrimSpace(digits)
		}
	}
	if r := []rune(name); len(r) > 48 {
		name = string(r[:47]) + "…"
	}
	return name
}
