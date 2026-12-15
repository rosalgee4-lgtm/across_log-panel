package geoip

import "strings"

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

// ownerBrands maps fragments of the database's operator field to the name people
// know the network by. Order matters: the first match wins.
var ownerBrands = []struct{ fragment, brand string }{
	{"阿里", "阿里云"}, {"alibaba", "阿里云"}, {"aliyun", "阿里云"},
	{"腾讯", "腾讯云"}, {"tencent", "腾讯云"},
	{"华为", "华为云"}, {"huawei", "华为云"},
	{"百度", "百度云"}, {"baidu", "百度云"},
	{"京东", "京东云"}, {"金山", "金山云"}, {"ucloud", "UCloud"}, {"优刻得", "UCloud"}, {"青云", "青云"}, {"七牛", "七牛云"}, {"网宿", "网宿"},
	{"字节", "火山引擎"}, {"bytedance", "火山引擎"}, {"byteplus", "火山引擎"},
	{"amazon", "亚马逊 AWS"}, {"google", "Google"}, {"microsoft", "微软 Azure"}, {"cloudflare", "Cloudflare"},
	{"akamai", "Akamai"}, {"linode", "Akamai (Linode)"}, {"fastly", "Fastly"}, {"facebook", "Meta"}, {"meta platforms", "Meta"},
	{"apple", "Apple"}, {"oracle", "甲骨文云"}, {"digitalocean", "DigitalOcean"}, {"vultr", "Vultr"}, {"choopa", "Vultr"},
	{"constant company", "Vultr"}, {"hetzner", "Hetzner"}, {"ovh", "OVH"}, {"netflix", "Netflix"}, {"telegram", "Telegram"},
	{"twitter", "X (Twitter)"}, {"github", "GitHub"}, {"zenlayer", "Zenlayer"}, {"leaseweb", "Leaseweb"}, {"contabo", "Contabo"},
	{"cogent", "Cogent"}, {"level 3", "Lumen"}, {"lumen", "Lumen"},
}

// ownerBrand recognises well-known cloud, CDN and platform operators.
func ownerBrand(isp string) string {
	lower := strings.ToLower(isp)
	for _, b := range ownerBrands {
		if strings.Contains(lower, b.fragment) {
			return b.brand
		}
	}
	return ""
}
