package geoip

import (
	"bufio"
	"bytes"
	"compress/gzip"
	_ "embed"
	"encoding/binary"
	"fmt"
	"io"
	"net/netip"
	"os"
	"sort"
	"strconv"
	"strings"
)

// The IP-to-ASN table from iptoasn.com (public domain). Every routed IP range maps
// to the autonomous system announcing it, which is what reliably tells a cloud or
// CDN apart: 阿里云, Cloudflare and the like each announce from a few fixed ASNs.
//
// Line format, tab separated: range_start, range_end, AS number, country, "NAME - Org".
//
//go:embed data/ip2asn-combined.tsv.gz
var embeddedASN []byte

const asnFileName = "ip2asn-combined.tsv.gz"

type asnRange4 struct{ start, end, asn uint32 }

type asnRange6 struct {
	start, end [16]byte
	asn        uint32
}

// asnTable answers "which AS announces this IP".
type asnTable struct {
	v4    []asnRange4
	v6    []asnRange6
	names map[uint32]string // AS number -> "NAME - Org"
}

func loadASNTable(gz []byte) (*asnTable, error) {
	zr, err := gzip.NewReader(bytes.NewReader(gz))
	if err != nil {
		return nil, err
	}
	defer zr.Close()

	t := &asnTable{names: make(map[uint32]string, 90000)}
	sc := bufio.NewScanner(zr)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for sc.Scan() {
		fields := strings.SplitN(sc.Text(), "\t", 5)
		if len(fields) < 5 {
			continue
		}
		asn, err := strconv.ParseUint(fields[2], 10, 32)
		if err != nil || asn == 0 { // 0 = not routed
			continue
		}
		start, err1 := netip.ParseAddr(fields[0])
		end, err2 := netip.ParseAddr(fields[1])
		if err1 != nil || err2 != nil || start.Is4() != end.Is4() {
			continue
		}
		if start.Is4() {
			s, e := start.As4(), end.As4()
			t.v4 = append(t.v4, asnRange4{binary.BigEndian.Uint32(s[:]), binary.BigEndian.Uint32(e[:]), uint32(asn)})
		} else {
			t.v6 = append(t.v6, asnRange6{start.As16(), end.As16(), uint32(asn)})
		}
		if _, ok := t.names[uint32(asn)]; !ok {
			t.names[uint32(asn)] = fields[4]
		}
	}
	if err := sc.Err(); err != nil && err != io.EOF {
		return nil, err
	}
	if len(t.v4) == 0 {
		return nil, fmt.Errorf("no usable rows")
	}
	// The published file is sorted; sort anyway so a hand-edited one still works.
	sort.Slice(t.v4, func(i, j int) bool { return t.v4[i].start < t.v4[j].start })
	sort.Slice(t.v6, func(i, j int) bool { return bytes.Compare(t.v6[i].start[:], t.v6[j].start[:]) < 0 })
	return t, nil
}

// lookup returns the AS number announcing addr and its registry description,
// or 0 when the address is not routed or not in the table.
func (t *asnTable) lookup(addr netip.Addr) (uint32, string) {
	if t == nil {
		return 0, ""
	}
	if addr.Is4() {
		b := addr.As4()
		ip := binary.BigEndian.Uint32(b[:])
		i := sort.Search(len(t.v4), func(i int) bool { return t.v4[i].start > ip }) - 1
		if i >= 0 && ip <= t.v4[i].end {
			return t.v4[i].asn, t.names[t.v4[i].asn]
		}
		return 0, ""
	}
	ip := addr.As16()
	i := sort.Search(len(t.v6), func(i int) bool { return bytes.Compare(t.v6[i].start[:], ip[:]) > 0 }) - 1
	if i >= 0 && bytes.Compare(ip[:], t.v6[i].end[:]) <= 0 {
		return t.v6[i].asn, t.names[t.v6[i].asn]
	}
	return 0, ""
}

// openASNTable prefers a newer copy in the data directory over the embedded one.
func openASNTable(dataDir string) (*asnTable, string, error) {
	path := dataDir + string(os.PathSeparator) + asnFileName
	if data, err := os.ReadFile(path); err == nil {
		if t, err := loadASNTable(data); err == nil {
			return t, path, nil
		}
	}
	t, err := loadASNTable(embeddedASN)
	return t, "内置", err
}
