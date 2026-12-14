package mdns

import (
	"net"
	"testing"

	"golang.org/x/net/dns/dnsmessage"
)

func query(t *testing.T, name string, typ dnsmessage.Type) []byte {
	t.Helper()
	b := dnsmessage.NewBuilder(nil, dnsmessage.Header{ID: 7})
	b.StartQuestions()
	b.Question(dnsmessage.Question{Name: dnsmessage.MustNewName(name), Type: typ, Class: dnsmessage.ClassINET})
	pkt, err := b.Finish()
	if err != nil {
		t.Fatal(err)
	}
	return pkt
}

func parse(t *testing.T, pkt []byte) (dnsmessage.Header, []dnsmessage.Resource) {
	t.Helper()
	var m dnsmessage.Message
	if err := m.Unpack(pkt); err != nil {
		t.Fatal(err)
	}
	return m.Header, m.Answers
}

func testResponder() *responder {
	r := newRecords(Service{Instance: sanitizeInstance("Flipboard on mac.mini"), Port: 3547, TXT: []string{"id=abc", "proto=1"}, HostID: "abc"})
	r.ips = func() []net.IP { return []net.IP{net.IPv4(192, 168, 1, 20)} }
	return r
}

func TestBrowseAnswer(t *testing.T) {
	r := testResponder()
	pkt, unicast := r.answer(query(t, "_flipboard._tcp.local.", dnsmessage.TypePTR), &net.UDPAddr{Port: 5353})
	if pkt == nil || unicast {
		t.Fatal("expected multicast answer")
	}
	h, ans := parse(t, pkt)
	if !h.Response || h.ID != 0 || len(ans) != 4 {
		t.Fatalf("header %+v answers %d", h, len(ans))
	}
	ptr := ans[0].Body.(*dnsmessage.PTRResource)
	if ptr.PTR.String() != "Flipboard on mac-mini._flipboard._tcp.local." {
		t.Fatalf("ptr %s", ptr.PTR)
	}
	srv := ans[1].Body.(*dnsmessage.SRVResource)
	if srv.Port != 3547 || srv.Target.String() != "flipboard-abc.local." {
		t.Fatalf("srv %+v", srv)
	}
	if ans[1].Header.Class != dnsmessage.ClassINET|cacheFlush {
		t.Fatal("missing cache flush")
	}
	if txt := ans[2].Body.(*dnsmessage.TXTResource); txt.TXT[0] != "id=abc" {
		t.Fatalf("txt %+v", txt)
	}
	if a := ans[3].Body.(*dnsmessage.AResource); a.A != [4]byte{192, 168, 1, 20} {
		t.Fatalf("a %+v", a)
	}
}

func TestLegacyUnicastAndIgnore(t *testing.T) {
	r := testResponder()
	pkt, unicast := r.answer(query(t, "flipboard-abc.local.", dnsmessage.TypeA), &net.UDPAddr{Port: 49152})
	if !unicast {
		t.Fatal("expected unicast")
	}
	h, ans := parse(t, pkt)
	if h.ID != 7 || len(ans) != 1 || ans[0].Header.Class != dnsmessage.ClassINET {
		t.Fatalf("%+v %+v", h, ans)
	}
	if pkt, _ := r.answer(query(t, "_airplay._tcp.local.", dnsmessage.TypePTR), nil); pkt != nil {
		t.Fatal("answered foreign query")
	}
}

func TestGoodbye(t *testing.T) {
	r := testResponder()
	pkt, err := r.response(0, nil, true, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, ans := parse(t, pkt)
	for _, a := range ans {
		if a.Header.TTL != 0 {
			t.Fatal("goodbye TTL must be 0")
		}
	}
}
