package zipstream

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"testing"
)

func TestRemoteURLPolicy(t *testing.T) {
	policy := RemotePolicy{}
	if _, err := ValidateRemoteURL("https://downloads.example", policy); !errors.Is(err, ErrRemoteDisabled) {
		t.Fatal(err)
	}
	policy.AllowRemoteURLs = true
	policy.AllowedHosts = []string{"downloads.example", ".files.example"}
	for _, raw := range []string{"https://downloads.example:443/a", "https://A.Files.Example./b"} {
		if _, err := ValidateRemoteURL(raw, policy); err != nil {
			t.Errorf("%s: %v", raw, err)
		}
	}
	for _, raw := range []string{
		"file:///tmp/archive.zip", "http://downloads.example", "https://downloads.example:99999/",
		"https://downloads.example:/", "https://files.example", "https://evil-files.example",
		"https://downloads.example.unlisted.invalid", "https://downloads.example@unlisted.invalid",
		"https://user:password@downloads.example", "https://[fe80::1%25zone]/",
		"https://downloads.example./\r\n", "https:///empty-host", "//downloads.example/a",
	} {
		if _, err := ValidateRemoteURL(raw, policy); !errors.Is(err, ErrRemoteBlocked) {
			t.Errorf("ValidateRemoteURL(%q) = %v", raw, err)
		}
	}
	policy.AllowInsecureHTTP = true
	policy.AllowPrivateIPs = true
	policy.AllowedHosts = nil
	if _, err := ValidateRemoteURL("http://127.0.0.1:8000", policy); err != nil {
		t.Fatal(err)
	}
	if _, err := ValidateRemoteURL("http://[fd00:ec2::254]/", policy); !errors.Is(err, ErrRemoteBlocked) {
		t.Fatal(err)
	}
}

func TestIsBlockedIP(t *testing.T) {
	for _, raw := range []string{
		"0.0.0.1", "10.0.0.1", "127.1.2.3", "172.16.0.1", "192.168.0.1", "100.64.0.0",
		"100.127.255.255", "100.100.100.200", "168.63.129.16", "169.254.169.254", "192.0.0.1", "192.0.2.1",
		"198.18.0.1", "198.51.100.1", "203.0.113.1", "239.255.255.250", "240.0.0.1", "255.255.255.255",
		"::", "::1", "::2", "::ffff:127.0.0.1", "::ffff:100.100.100.200", "::ffff:168.63.129.16",
		"fe80::1", "ff02::1", "fd00:ec2::254", "64:ff9b::a00:1", "64:ff9b:1::1",
		"100::1", "100:0:0:1::1", "2001::1", "2001:2::1", "2001:10::1",
		"2001:db8::1", "2002::1", "3fff::1", "5f00::1", "fc00::1",
		"fec0::1", "fe80::1%zone",
	} {
		if !IsBlockedIP(netip.MustParseAddr(raw)) {
			t.Errorf("allowed %s", raw)
		}
	}
	for _, raw := range []string{
		"8.8.8.8", "::ffff:8.8.8.8", "100.128.0.1",
		"2001:1::1", "2001:1::2", "2001:1::3", "2001:3::1", "2001:4:112::1", "2001:20::1", "2001:30::1",
		"2001:4860:4860::8888", "2606:4700:4700::1111", "2620:4f:8000::1",
	} {
		if IsBlockedIP(netip.MustParseAddr(raw)) {
			t.Errorf("blocked %s", raw)
		}
	}
}

type resolverFunc func(context.Context, string, string) ([]netip.Addr, error)

func (f resolverFunc) LookupNetIP(ctx context.Context, network, host string) ([]netip.Addr, error) {
	return f(ctx, network, host)
}

func TestRemoteDNSPinsLiteralAndRejectsMixedAnswers(t *testing.T) {
	ctx := context.Background()
	policy := RemotePolicy{AllowRemoteURLs: true, AllowedHosts: []string{"files.example"}}
	resolutions, attempts := 0, 0
	public := netip.MustParseAddr("8.8.8.8")
	private := netip.MustParseAddr("10.0.0.1")
	policy.Resolver = resolverFunc(func(_ context.Context, network, host string) ([]netip.Addr, error) {
		resolutions++
		if network != "ip" || host != "files.example" {
			t.Fatalf("unexpected DNS lookup %q %q", network, host)
		}
		if resolutions == 1 {
			return []netip.Addr{public}, nil
		}
		return []netip.Addr{public, private}, nil
	})
	policy.BaseDialer = func(_ context.Context, network, address string) (net.Conn, error) {
		attempts++
		if network != "tcp" || address != "8.8.8.8:443" {
			t.Fatalf("dial must use validated literal; got %q %q", network, address)
		}
		local, peer := net.Pipe()
		peer.Close()
		return local, nil
	}
	client, err := NewRemoteClient(policy)
	if err != nil {
		t.Fatal(err)
	}
	defer client.client.CloseIdleConnections()
	conn, err := client.dialContext(ctx, "tcp", "files.example:443")
	if err != nil {
		t.Fatal(err)
	}
	conn.Close()
	if _, err := client.dialContext(ctx, "tcp", "files.example:443"); !errors.Is(err, ErrRemoteBlocked) {
		t.Fatal(err)
	}
	if resolutions != 2 || attempts != 1 {
		t.Fatalf("DNS resolutions %d, dial attempts %d", resolutions, attempts)
	}
}

func TestRemoteDNSIPv6SpecialPurposePolicy(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name    string
		addr    string
		blocked bool
	}{
		{name: "benchmarking_blocked", addr: "2001:2::1", blocked: true},
		{name: "srv6_blocked", addr: "5f00::1", blocked: true},
		{name: "amt_exception_allowed", addr: "2001:3::1", blocked: false},
		{name: "as112_direct_allowed", addr: "2620:4f:8000::1", blocked: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ip := netip.MustParseAddr(tc.addr)
			policy := RemotePolicy{
				AllowRemoteURLs: true,
				AllowedHosts:    []string{"ipv6.example"},
				Resolver: resolverFunc(func(context.Context, string, string) ([]netip.Addr, error) {
					return []netip.Addr{ip}, nil
				}),
				BaseDialer: func(_ context.Context, _, address string) (net.Conn, error) {
					if address != "["+tc.addr+"]:443" {
						t.Fatalf("unexpected dial address %q", address)
					}
					local, peer := net.Pipe()
					peer.Close()
					return local, nil
				},
			}
			client, err := NewRemoteClient(policy)
			if err != nil {
				t.Fatal(err)
			}
			defer client.client.CloseIdleConnections()
			conn, err := client.dialContext(ctx, "tcp", "ipv6.example:443")
			if tc.blocked {
				if !errors.Is(err, ErrRemoteBlocked) {
					t.Fatalf("expected ErrRemoteBlocked for %s, got %v", tc.addr, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("expected %s to be allowed, got %v", tc.addr, err)
			}
			_ = conn.Close()
		})
	}
}

func TestRemoteProbeRedirectAndBounds(t *testing.T) {
	ctx := context.Background()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/known":
			w.Header().Set("Content-Length", "4")
			if r.Method != http.MethodHead {
				_, _ = io.WriteString(w, "1234")
			}
		case "/large-header":
			w.Header().Set("Content-Length", "5")
			w.WriteHeader(http.StatusOK)
		case "/exact-body":
			w.(http.Flusher).Flush()
			_, _ = io.WriteString(w, "1234")
		case "/large-body":
			w.(http.Flusher).Flush()
			_, _ = io.WriteString(w, "12345")
		case "/redirect":
			http.Redirect(w, r, "/known", http.StatusFound)
		case "/blocked":
			http.Redirect(w, r, "http://169.254.169.254/forbidden?token=redact-me", http.StatusFound)
		case "/loop":
			http.Redirect(w, r, "/loop", http.StatusFound)
		default:
			http.Error(w, "not found", http.StatusNotFound)
		}
	}))
	defer server.Close()
	client, err := NewRemoteClient(RemotePolicy{
		AllowRemoteURLs: true, AllowInsecureHTTP: true, AllowPrivateIPs: true, MaxFileSize: 4, MaxRedirects: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer client.client.CloseIdleConnections()
	if n, known, err := client.ProbeSize(ctx, server.URL+"/known"); err != nil || !known || n != 4 {
		t.Fatalf("probe size %d, known %t, %v", n, known, err)
	}
	for _, path := range []string{"/known", "/redirect", "/exact-body", "/large-body"} {
		body, n, known, err := client.Open(ctx, server.URL+path)
		wantKnown := path == "/known" || path == "/redirect"
		if err != nil || known != wantKnown || known && n != 4 {
			t.Fatalf("open %s (length %d, known %t): %v", path, n, known, err)
		}
		data, err := io.ReadAll(body)
		_ = body.Close()
		if string(data) != "1234" || path == "/large-body" && !errors.Is(err, ErrLimitExceeded) ||
			path != "/large-body" && err != nil {
			t.Fatalf("read %s: %q, %v", path, data, err)
		}
	}
	if _, _, err := client.ProbeSize(ctx, server.URL+"/large-header"); !errors.Is(err, ErrLimitExceeded) {
		t.Fatal(err)
	}
	if _, _, _, err := client.Open(ctx, server.URL+"/large-header"); !errors.Is(err, ErrLimitExceeded) {
		t.Fatal(err)
	}
	for _, test := range []struct {
		path string
		kind error
	}{
		{"/blocked", ErrRemoteBlocked}, {"/loop", ErrRemoteBlocked}, {"/missing", ErrRemoteFailed},
	} {
		if _, _, _, err := client.Open(ctx, server.URL+test.path+"?token=redact-me"); !errors.Is(err, test.kind) ||
			strings.Contains(err.Error(), "redact-me") || strings.Contains(err.Error(), "token") {
			t.Fatalf("%s error %v", test.path, err)
		}
	}

	prior, _ := url.Parse("https://a.example/start")
	next, _ := http.NewRequest(http.MethodGet, "https://b.example/target", nil)
	next.Header.Set("Authorization", "private")
	next.Header.Set("Cookie", "private")
	next.Header.Set("Referer", "https://a.example/start?token=private")
	if err := client.checkRedirect(next, []*http.Request{{URL: prior}}); err != nil {
		t.Fatal(err)
	}
	for _, header := range []string{"Authorization", "Cookie", "Referer"} {
		if next.Header.Get(header) != "" {
			t.Errorf("forwarded %s to a different host", header)
		}
	}

	disabled, err := NewRemoteClient(RemotePolicy{})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := disabled.Open(ctx, server.URL); !errors.Is(err, ErrRemoteDisabled) {
		t.Fatal(err)
	}
}

func TestRemoteTransportErrorRedaction(t *testing.T) {
	client, err := NewRemoteClient(RemotePolicy{
		AllowRemoteURLs: true,
		Resolver: resolverFunc(func(context.Context, string, string) ([]netip.Addr, error) {
			return nil, errors.New("test-only resolver detail")
		}),
	})
	if err != nil {
		t.Fatal(err)
	}
	_, _, _, err = client.Open(context.Background(), "https://files.example/a?token=redact-me")
	if !errors.Is(err, ErrRemoteFailed) || strings.Contains(err.Error(), "redact-me") || strings.Contains(err.Error(), "resolver detail") {
		t.Fatal(err)
	}
}
