package mdns

import (
	"context"
	"errors"
	"log"
	"net"
	"strings"
	"time"

	"golang.org/x/net/dns/dnsmessage"
	"golang.org/x/net/ipv4"
)

var (
	group     = net.IPv4(224, 0, 0, 251)
	groupAddr = &net.UDPAddr{IP: group, Port: 5353}
)

const (
	ttlShared  = 4500 // PTR records (RFC 6762 §10)
	ttlUnique  = 120  // SRV, TXT, A
	cacheFlush = 0x8000
)

// responder is a minimal mDNS responder for a single DNS-SD service.
type responder struct {
	svc      Service
	service  string // "_flipboard._tcp.local."
	instance string // "<Instance>._flipboard._tcp.local."
	host     string // "flipboard-<id>.local."
	ips      func() []net.IP
	conn     *net.UDPConn
	pc       *ipv4.PacketConn
}

func newResponder(svc Service) (*responder, error) {
	r := newRecords(svc)
	conn, err := net.ListenMulticastUDP("udp4", nil, groupAddr)
	if err != nil {
		return nil, err
	}
	r.conn = conn
	r.pc = ipv4.NewPacketConn(conn)
	_ = r.pc.SetMulticastTTL(255)
	_ = r.pc.SetMulticastLoopback(true)
	ifaces, _ := net.Interfaces()
	for i := range ifaces {
		ifi := &ifaces[i]
		if ifi.Flags&net.FlagUp != 0 && ifi.Flags&net.FlagMulticast != 0 {
			_ = r.pc.JoinGroup(ifi, &net.UDPAddr{IP: group})
		}
	}
	return r, nil
}

func newRecords(svc Service) *responder {
	id := svc.HostID
	if id == "" {
		id = "server"
	}
	return &responder{
		svc:      svc,
		service:  ServiceType + ".local.",
		instance: svc.Instance + "." + ServiceType + ".local.",
		host:     "flipboard-" + id + ".local.",
		ips:      localIPv4s,
	}
}

func (r *responder) run(ctx context.Context) {
	go func() {
		<-ctx.Done()
		if pkt, err := r.response(0, nil, true, 0); err == nil {
			_, _ = r.conn.WriteToUDP(pkt, groupAddr)
		}
		r.conn.Close()
	}()
	go func() { // announce (RFC 6762 §8.3), then refresh periodically
		delays := []time.Duration{0, time.Second, 2 * time.Second}
		for i := 0; ; i++ {
			d := 30 * time.Minute
			if i < len(delays) {
				d = delays[i]
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(d):
			}
			if pkt, err := r.response(0, nil, true, -1); err == nil {
				_, _ = r.conn.WriteToUDP(pkt, groupAddr)
			}
		}
	}()
	buf := make([]byte, 9000)
	for {
		n, src, err := r.conn.ReadFromUDP(buf)
		if err != nil {
			if !errors.Is(err, net.ErrClosed) {
				log.Printf("mdns: read: %v", err)
			}
			return
		}
		pkt, unicast := r.answer(buf[:n], src)
		if pkt == nil {
			continue
		}
		dst := groupAddr
		if unicast {
			dst = src
		}
		_, _ = r.conn.WriteToUDP(pkt, dst)
	}
}

// answer returns a response to query, or nil if it asks nothing about us.
// unicast reports that the reply must go straight back to src (legacy
// one-shot queries from a port other than 5353, RFC 6762 §6.7).
func (r *responder) answer(query []byte, src *net.UDPAddr) (pkt []byte, unicast bool) {
	var p dnsmessage.Parser
	h, err := p.Start(query)
	if err != nil || h.Response {
		return nil, false
	}
	qs, err := p.AllQuestions()
	if err != nil {
		return nil, false
	}
	want := map[dnsmessage.Type]bool{}
	for _, q := range qs {
		name := strings.ToLower(q.Name.String())
		t := q.Type
		switch {
		case name == strings.ToLower(r.service) && (t == dnsmessage.TypePTR || t == dnsmessage.TypeALL):
			want[dnsmessage.TypePTR] = true
		case name == "_services._dns-sd._udp.local." && (t == dnsmessage.TypePTR || t == dnsmessage.TypeALL):
			want[typeEnum] = true
		case name == strings.ToLower(r.instance) && (t == dnsmessage.TypeSRV || t == dnsmessage.TypeTXT || t == dnsmessage.TypeALL):
			want[dnsmessage.TypeSRV] = true
		case name == strings.ToLower(r.host) && (t == dnsmessage.TypeA || t == dnsmessage.TypeALL):
			want[dnsmessage.TypeA] = true
		}
	}
	if len(want) == 0 {
		return nil, false
	}
	legacy := src != nil && src.Port != 5353
	var id uint16
	var echo []dnsmessage.Question
	if legacy {
		id, echo = h.ID, qs
	}
	scope := -1
	switch {
	case want[dnsmessage.TypePTR] || want[dnsmessage.TypeSRV]:
		scope = -1 // full record set
	case want[typeEnum]:
		scope = 1
	case want[dnsmessage.TypeA]:
		scope = 2
	}
	pkt, err = r.response(id, echo, false, scope)
	if err != nil {
		return nil, false
	}
	return pkt, legacy
}

// a pseudo type used internally to mark service-type enumeration queries.
const typeEnum dnsmessage.Type = 0xFFFE

// response builds a packet. scope -1 sends PTR+SRV+TXT+A, 1 only the
// service-enumeration PTR, 2 only A records, 0 is a goodbye with every
// record at TTL 0 (goodbye=true).
func (r *responder) response(id uint16, questions []dnsmessage.Question, goodbye bool, scope int) ([]byte, error) {
	b := dnsmessage.NewBuilder(nil, dnsmessage.Header{ID: id, Response: true, Authoritative: true})
	b.EnableCompression()
	if len(questions) > 0 {
		if err := b.StartQuestions(); err != nil {
			return nil, err
		}
		for _, q := range questions {
			if err := b.Question(q); err != nil {
				return nil, err
			}
		}
	}
	if err := b.StartAnswers(); err != nil {
		return nil, err
	}
	ttl := func(t uint32) uint32 {
		if goodbye {
			return 0
		}
		return t
	}
	flush := dnsmessage.Class(cacheFlush)
	if id != 0 {
		flush = 0 // no cache-flush bit in legacy unicast replies
	}
	name := func(s string) dnsmessage.Name { return dnsmessage.MustNewName(s) }
	hdr := func(n string, cls dnsmessage.Class, t uint32) dnsmessage.ResourceHeader {
		return dnsmessage.ResourceHeader{Name: name(n), Class: dnsmessage.ClassINET | cls, TTL: ttl(t)}
	}
	full := scope == -1 || goodbye
	if scope == 1 {
		if err := b.PTRResource(hdr("_services._dns-sd._udp.local.", 0, ttlShared), dnsmessage.PTRResource{PTR: name(r.service)}); err != nil {
			return nil, err
		}
	}
	if full {
		if err := b.PTRResource(hdr(r.service, 0, ttlShared), dnsmessage.PTRResource{PTR: name(r.instance)}); err != nil {
			return nil, err
		}
		if err := b.SRVResource(hdr(r.instance, flush, ttlUnique), dnsmessage.SRVResource{Port: uint16(r.svc.Port), Target: name(r.host)}); err != nil {
			return nil, err
		}
		txt := r.svc.TXT
		if len(txt) == 0 {
			txt = []string{""}
		}
		if err := b.TXTResource(hdr(r.instance, flush, ttlUnique), dnsmessage.TXTResource{TXT: txt}); err != nil {
			return nil, err
		}
	}
	if full || scope == 2 {
		for _, ip := range r.ips() {
			var a [4]byte
			copy(a[:], ip.To4())
			if err := b.AResource(hdr(r.host, flush, ttlUnique), dnsmessage.AResource{A: a}); err != nil {
				return nil, err
			}
		}
	}
	return b.Finish()
}

// localIPv4s lists the addresses of up, non-loopback interfaces.
func localIPv4s() []net.IP {
	var out []net.IP
	ifaces, _ := net.Interfaces()
	for _, ifi := range ifaces {
		if ifi.Flags&net.FlagUp == 0 || ifi.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, _ := ifi.Addrs()
		for _, a := range addrs {
			if n, ok := a.(*net.IPNet); ok && n.IP.To4() != nil && !n.IP.IsLinkLocalUnicast() {
				out = append(out, n.IP.To4())
			}
		}
	}
	return out
}
