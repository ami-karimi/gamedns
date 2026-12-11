package dns

import (
	"fmt"
	"net"
	"testing"
	"time"

	"github.com/miekg/dns"
	"hyperdns/internal/core/matcher"
	"hyperdns/internal/core/upstream"
	"hyperdns/internal/database"
)

// startLeakyUpstream answers every question with an A record. It exists so a
// test can prove a PROXY answer never reaches the upstream: if the handler
// falls through, the answer contains 192.0.2.55 and the assertion fails.
func startLeakyUpstream(t *testing.T) *upstream.UpstreamPool {
	t.Helper()
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen upstream: %v", err)
	}
	srv := &dns.Server{PacketConn: pc, Handler: dns.HandlerFunc(func(w dns.ResponseWriter, r *dns.Msg) {
		m := new(dns.Msg)
		m.SetReply(r)
		if len(r.Question) == 1 {
			if rr, err := dns.NewRR(fmt.Sprintf("%s 60 IN A 192.0.2.55", r.Question[0].Name)); err == nil {
				m.Answer = append(m.Answer, rr)
			}
		}
		_ = w.WriteMsg(m)
	})}
	go func() { _ = srv.ActivateAndServe() }()
	t.Cleanup(func() { _ = srv.Shutdown() })
	return upstream.NewUpstreamPool([]string{pc.LocalAddr().String()}, 500*time.Millisecond, false, "")
}

func proxyHandler(t *testing.T, publicIP string) *Handler {
	t.Helper()
	m := matcher.NewMatcher()
	m.SetCustomRules([]string{"proxied.test"}, []string{"blocked.test"}, nil, nil)
	return NewHandler(&dummyAccess{}, nil, m, startLeakyUpstream(t), nil, publicIP)
}

func ask(t *testing.T, h *Handler, name string, qtype uint16) *dns.Msg {
	t.Helper()
	req := new(dns.Msg)
	req.SetQuestion(name, qtype)
	resp := h.ProcessQuery(req, "127.0.0.1")
	if resp == nil {
		t.Fatalf("nil response for %s type %d", name, qtype)
	}
	return resp
}

func hasAnswerIP(resp *dns.Msg, ip string) bool {
	for _, rr := range resp.Answer {
		if a, ok := rr.(*dns.A); ok && a.A.String() == ip {
			return true
		}
	}
	return false
}

func TestProxiedANameAnswersOnlyA(t *testing.T) {
	h := proxyHandler(t, "203.0.113.9")

	resp := ask(t, h, "proxied.test.", dns.TypeA)
	if resp.Rcode != dns.RcodeSuccess {
		t.Fatalf("A: rcode = %s, want NOERROR", dns.RcodeToString[resp.Rcode])
	}
	if !hasAnswerIP(resp, "203.0.113.9") {
		t.Fatalf("A: answers = %v, want the proxied IP", resp.Answer)
	}
	if hasAnswerIP(resp, "192.0.2.55") {
		t.Fatal("A: upstream answer leaked through a PROXY rule")
	}
}

// TestProxiedNameNeverLeaksOtherQtypes is the regression test for the HTTPS/SVCB
// (and MX/TXT/CNAME) fall-through: the handler used to reach the upstream for
// every qtype except A/AAAA, handing the client the origin's real records.
func TestProxiedNameNeverLeaksOtherQtypes(t *testing.T) {
	h := proxyHandler(t, "203.0.113.9")

	for _, tc := range []struct {
		name  string
		qtype uint16
	}{
		{"AAAA", dns.TypeAAAA},
		{"HTTPS", dns.TypeHTTPS},
		{"SVCB", dns.TypeSVCB},
		{"MX", dns.TypeMX},
		{"TXT", dns.TypeTXT},
		{"CNAME", dns.TypeCNAME},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resp := ask(t, h, "proxied.test.", tc.qtype)
			if resp.Rcode != dns.RcodeSuccess {
				t.Fatalf("rcode = %s, want NOERROR (NODATA)", dns.RcodeToString[resp.Rcode])
			}
			if len(resp.Answer) != 0 {
				t.Fatalf("answers = %v, want empty NODATA", resp.Answer)
			}
		})
	}
}

func TestProxiedNameWithoutPublicIPFailsLoudly(t *testing.T) {
	h := proxyHandler(t, "")
	resp := ask(t, h, "proxied.test.", dns.TypeA)
	if resp.Rcode != dns.RcodeServerFailure {
		t.Fatalf("rcode = %s, want SERVFAIL when the public IP is unset", dns.RcodeToString[resp.Rcode])
	}
	if len(resp.Answer) != 0 {
		t.Fatalf("answers = %v, want none", resp.Answer)
	}
}

func TestProxiedAnswerFollowsLivePublicIPSource(t *testing.T) {
	h := proxyHandler(t, "203.0.113.9")
	current := "198.51.100.7"
	h.SetPublicIPSource(func() string { return current })

	resp := ask(t, h, "proxied.test.", dns.TypeA)
	if !hasAnswerIP(resp, "198.51.100.7") {
		t.Fatalf("answers = %v, want the source's IP", resp.Answer)
	}

	current = "198.51.100.8"
	resp = ask(t, h, "proxied.test.", dns.TypeA)
	if !hasAnswerIP(resp, "198.51.100.8") {
		t.Fatalf("answers = %v, want the updated source IP", resp.Answer)
	}
}

type fakeExitResolver struct {
	ip                     string
	ok                     bool
	configured             bool
	domain, rule, clientID string
}

func (f *fakeExitResolver) Configured() bool { return f.configured }

func (f *fakeExitResolver) ResolveExit(domain, rule, clientID string) (string, bool) {
	f.domain, f.rule, f.clientID = domain, rule, clientID
	return f.ip, f.ok
}

type idAccess struct{}

func (idAccess) IsIPAllowed(string) (*database.Client, bool) {
	return &database.Client{ID: "client-1", Name: "tester"}, true
}
func (idAccess) IsAllowAll() bool { return true }

func TestProxiedAnswerUsesExitResolver(t *testing.T) {
	h := proxyHandler(t, "203.0.113.9")
	h.access = idAccess{}
	r := &fakeExitResolver{ip: "198.51.100.42", ok: true}
	h.SetExitResolver(r)

	resp := ask(t, h, "proxied.test.", dns.TypeA)
	if !hasAnswerIP(resp, "198.51.100.42") {
		t.Fatalf("answers = %v, want the exit node IP", resp.Answer)
	}
	if r.domain != "proxied.test" || r.rule != matcher.RuleCustomProxy || r.clientID != "client-1" {
		t.Fatalf("resolver saw domain=%q rule=%q client=%q", r.domain, r.rule, r.clientID)
	}

	r.ok = false
	resp = ask(t, h, "proxied.test.", dns.TypeA)
	if !hasAnswerIP(resp, "203.0.113.9") {
		t.Fatalf("fallback answers = %v, want the local public IP", resp.Answer)
	}

	// Once the deployment is multi-location, a missing node must fail closed.
	r.configured = true
	resp = ask(t, h, "proxied.test.", dns.TypeA)
	if resp.Rcode != dns.RcodeServerFailure {
		t.Fatalf("no-node rcode = %s, want SERVFAIL", dns.RcodeToString[resp.Rcode])
	}
}

func TestBlockedNameStillSinkholes(t *testing.T) {
	h := proxyHandler(t, "203.0.113.9")
	resp := ask(t, h, "blocked.test.", dns.TypeA)
	if !hasAnswerIP(resp, "0.0.0.0") {
		t.Fatalf("A: answers = %v, want 0.0.0.0", resp.Answer)
	}
	resp = ask(t, h, "blocked.test.", dns.TypeHTTPS)
	if len(resp.Answer) != 0 {
		t.Fatalf("HTTPS: answers = %v, want empty", resp.Answer)
	}
}
