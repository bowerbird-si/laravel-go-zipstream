package zipstream

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// IPResolver looks up addresses for a hostname. net.Resolver implements it.
type IPResolver interface {
	// LookupNetIP returns literal addresses for the selected IP network.
	LookupNetIP(ctx context.Context, network, host string) ([]netip.Addr, error)
}

// RemotePolicy configures network access for remote archive sources.
// The zero value disables fetching. Zero-valued limits use DefaultRemotePolicy.
type RemotePolicy struct {
	// AllowRemoteURLs permits fetching URLs.
	AllowRemoteURLs bool
	// AllowInsecureHTTP permits unencrypted HTTP in addition to HTTPS.
	AllowInsecureHTTP bool
	// AllowedHosts optionally restricts destinations to exact hosts or dotted suffixes.
	AllowedHosts []string
	// AllowPrivateIPs opts in to loopback and private unicast addresses.
	AllowPrivateIPs bool
	// ConnectTimeout bounds resolution and connection setup.
	ConnectTimeout time.Duration
	// ResponseHeaderTimeout bounds the wait for HTTP response headers.
	ResponseHeaderTimeout time.Duration
	// RequestTimeout bounds the entire request, including redirects and reading the body.
	RequestTimeout time.Duration
	// MaxRedirects limits the number of followed redirects.
	MaxRedirects int
	// MaxFileSize limits the number of response bytes accepted per file.
	MaxFileSize int64
	// Resolver supplies DNS results. The default is net.DefaultResolver.
	Resolver IPResolver
	// BaseDialer connects to a validated IP literal. The default is net.Dialer.DialContext.
	BaseDialer func(ctx context.Context, network, address string) (net.Conn, error)
}

// DefaultRemotePolicy returns a disabled policy with request and response size limits.
func DefaultRemotePolicy() RemotePolicy {
	return RemotePolicy{
		ConnectTimeout: 5 * time.Second, ResponseHeaderTimeout: 15 * time.Second,
		RequestTimeout: 5 * time.Minute, MaxRedirects: 5, MaxFileSize: 512 << 20,
	}
}

// ValidateRemoteURL checks a remote URL's scheme, host, IP literal, and credentials.
// It performs no network access.
func ValidateRemoteURL(rawURL string, policy RemotePolicy) (*url.URL, error) {
	if !policy.AllowRemoteURLs {
		return nil, failure("validate remote URL", ErrRemoteDisabled, "", nil)
	}
	u, err := url.Parse(rawURL)
	if err != nil || u.Host == "" || u.User != nil || u.Opaque != "" ||
		u.Scheme != "https" && !(policy.AllowInsecureHTTP && u.Scheme == "http") {
		return nil, failure("validate remote URL", ErrRemoteBlocked, "invalid scheme, authority, or credentials", nil)
	}
	host := canonicalHost(u.Hostname())
	ip, ipErr := netip.ParseAddr(host)
	if ipErr == nil {
		if ip.Zone() != "" || blockedByPolicy(ip, policy) {
			return nil, failure("validate remote URL", ErrRemoteBlocked, "IP address is disallowed", nil)
		}
	} else if !validDNSName(host) || strings.HasPrefix(u.Host, "[") {
		return nil, failure("validate remote URL", ErrRemoteBlocked, "invalid host", nil)
	}
	if port := u.Port(); port != "" {
		n, err := strconv.ParseUint(port, 10, 16)
		if err != nil || n == 0 {
			return nil, failure("validate remote URL", ErrRemoteBlocked, "invalid port", nil)
		}
	} else if strings.HasSuffix(u.Host, ":") {
		return nil, failure("validate remote URL", ErrRemoteBlocked, "empty port", nil)
	}
	if !hostAllowed(host, policy.AllowedHosts) {
		return nil, failure("validate remote URL", ErrRemoteBlocked, "host outside allowlist", nil)
	}
	return u, nil
}

func canonicalHost(host string) string { return strings.ToLower(strings.TrimSuffix(host, ".")) }

func validDNSName(host string) bool {
	if host == "" || len(host) > 253 {
		return false
	}
	for label := range strings.SplitSeq(host, ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for i := 0; i < len(label); i++ {
			b := label[i]
			if !asciiLetter(b) && (b < '0' || b > '9') && b != '-' {
				return false
			}
		}
	}
	return true
}

func hostAllowed(host string, allowlist []string) bool {
	if len(allowlist) == 0 {
		return true
	}
	for _, entry := range allowlist {
		entry = canonicalHost(entry)
		if host == entry || strings.HasPrefix(entry, ".") && strings.HasSuffix(host, entry) && len(host) > len(entry) {
			return true
		}
	}
	return false
}

// IsBlockedIP reports whether an address is unsuitable for a public remote source.
// IPv4-mapped addresses are tested against the IPv4 policy.
func IsBlockedIP(addr netip.Addr) bool {
	if addr.Zone() != "" {
		return true
	}
	addr = addr.Unmap()
	if !addr.IsGlobalUnicast() || addr.IsPrivate() {
		return true
	}
	for _, prefix := range globallyReachableIPv6Exceptions {
		if prefix.Contains(addr) {
			return false
		}
	}
	for _, prefix := range blockedPrefixes {
		if prefix.Contains(addr) {
			return true
		}
	}
	return false
}

// IANA IPv6 Special-Purpose globally-reachable exceptions inside 2001::/23.
var globallyReachableIPv6Exceptions = []netip.Prefix{
	netip.MustParsePrefix("2001:1::1/128"),
	netip.MustParsePrefix("2001:1::2/128"),
	netip.MustParsePrefix("2001:1::3/128"),
	netip.MustParsePrefix("2001:3::/32"),
	netip.MustParsePrefix("2001:4:112::/48"),
	netip.MustParsePrefix("2001:20::/28"),
	netip.MustParsePrefix("2001:30::/28"),
}

var blockedPrefixes = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("168.63.129.16/32"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("192.88.99.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"),
	// IANA IPv6 Special-Purpose non-globally-reachable and translation ranges.
	netip.MustParsePrefix("::/8"),
	netip.MustParsePrefix("64:ff9b::/96"),
	netip.MustParsePrefix("64:ff9b:1::/48"),
	netip.MustParsePrefix("100::/64"),
	netip.MustParsePrefix("100:0:0:1::/64"),
	netip.MustParsePrefix("2001::/23"),
	netip.MustParsePrefix("2001:db8::/32"),
	netip.MustParsePrefix("2002::/16"),
	netip.MustParsePrefix("3fff::/20"),
	netip.MustParsePrefix("5f00::/16"),
	netip.MustParsePrefix("fc00::/7"),
	netip.MustParsePrefix("fec0::/10"),
}

var ipv6Metadata = netip.MustParseAddr("fd00:ec2::254")

func blockedByPolicy(ip netip.Addr, p RemotePolicy) bool {
	if p.AllowPrivateIPs && ip.Zone() == "" {
		ip = ip.Unmap()
		if ip != ipv6Metadata && (ip.IsPrivate() || ip.IsLoopback()) {
			return false
		}
	}
	return IsBlockedIP(ip)
}

// RemoteClient opens policy-checked HTTP sources for STS\ZipStream\Models\HttpFile.
type RemoteClient struct {
	policy RemotePolicy
	client *http.Client
}

// NewRemoteClient creates a client with checked redirects, DNS, and direct IP dialing.
func NewRemoteClient(policy RemotePolicy) (*RemoteClient, error) {
	defaults := DefaultRemotePolicy()
	if policy.ConnectTimeout < 0 || policy.ResponseHeaderTimeout < 0 || policy.RequestTimeout < 0 ||
		policy.MaxRedirects < 0 || policy.MaxFileSize < 0 {
		return nil, failure("new remote client", ErrInvalidConfig, "negative remote limit", nil)
	}
	if policy.ConnectTimeout == 0 {
		policy.ConnectTimeout = defaults.ConnectTimeout
	}
	if policy.ResponseHeaderTimeout == 0 {
		policy.ResponseHeaderTimeout = defaults.ResponseHeaderTimeout
	}
	if policy.RequestTimeout == 0 {
		policy.RequestTimeout = defaults.RequestTimeout
	}
	if policy.MaxRedirects == 0 {
		policy.MaxRedirects = defaults.MaxRedirects
	}
	if policy.MaxFileSize == 0 {
		policy.MaxFileSize = defaults.MaxFileSize
	}
	policy.AllowedHosts = append([]string(nil), policy.AllowedHosts...)
	if policy.Resolver == nil {
		policy.Resolver = net.DefaultResolver
	}
	if policy.BaseDialer == nil {
		policy.BaseDialer = (&net.Dialer{Timeout: policy.ConnectTimeout}).DialContext
	}
	c := &RemoteClient{policy: policy}
	c.client = &http.Client{
		Timeout:       policy.RequestTimeout,
		CheckRedirect: c.checkRedirect,
		Transport: &http.Transport{
			DialContext:            c.dialContext,
			DisableCompression:     true,
			ResponseHeaderTimeout:  policy.ResponseHeaderTimeout,
			TLSHandshakeTimeout:    policy.ConnectTimeout,
			IdleConnTimeout:        90 * time.Second,
			MaxIdleConns:           16,
			MaxResponseHeaderBytes: 64 << 10,
			ForceAttemptHTTP2:      true,
		},
	}
	return c, nil
}

func (c *RemoteClient) checkRedirect(req *http.Request, via []*http.Request) error {
	if len(via) > c.policy.MaxRedirects {
		return failure("follow remote redirect", ErrRemoteBlocked, "redirect limit", nil)
	}
	if _, err := ValidateRemoteURL(req.URL.String(), c.policy); err != nil {
		return err
	}
	if len(via) != 0 {
		previous := via[len(via)-1].URL
		if !strings.EqualFold(previous.Host, req.URL.Host) || previous.Scheme != req.URL.Scheme {
			req.Header.Del("Authorization")
			req.Header.Del("Cookie")
		}
	}
	// A signed request URL may contain credentials in its path or query.
	req.Header.Del("Referer")
	return nil
}

func (c *RemoteClient) dialContext(ctx context.Context, network, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil || !hostAllowed(canonicalHost(host), c.policy.AllowedHosts) {
		return nil, failure("dial remote source", ErrRemoteBlocked, "invalid destination", nil)
	}
	ctx, cancel := context.WithTimeout(ctx, c.policy.ConnectTimeout)
	defer cancel()
	var ips []netip.Addr
	if ip, err := netip.ParseAddr(host); err == nil {
		ips = []netip.Addr{ip}
	} else {
		ips, err = c.policy.Resolver.LookupNetIP(ctx, "ip", host)
		if err != nil || len(ips) == 0 {
			return nil, remoteFailure("resolve remote host", err)
		}
	}
	// Reject mixed answers before dialing any address. DNS must never run again
	// inside the dialer, even if the resolver would return a different answer.
	for _, ip := range ips {
		if blockedByPolicy(ip, c.policy) {
			return nil, failure("dial remote source", ErrRemoteBlocked, "DNS returned a disallowed IP address", nil)
		}
	}
	for _, ip := range ips {
		conn, dialErr := c.policy.BaseDialer(ctx, network, net.JoinHostPort(ip.Unmap().String(), port))
		if dialErr == nil && conn != nil {
			return conn, nil
		}
		err = dialErr
	}
	return nil, remoteFailure("connect remote source", err)
}

func remoteFailure(op string, err error) error {
	switch {
	case errors.Is(err, context.Canceled):
		return failure(op, ErrRemoteFailed, "", context.Canceled)
	case errors.Is(err, context.DeadlineExceeded):
		return failure(op, ErrRemoteFailed, "", context.DeadlineExceeded)
	case errors.Is(err, ErrRemoteBlocked):
		return failure(op, ErrRemoteBlocked, "", nil)
	default:
		// net/http wraps transport errors with the original URL.
		return failure(op, ErrRemoteFailed, "", nil)
	}
}

func (c *RemoteClient) request(ctx context.Context, method, rawURL string) (*http.Response, error) {
	u, err := ValidateRemoteURL(rawURL, c.policy)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, method, u.String(), nil)
	if err != nil {
		return nil, remoteFailure("build remote request", err)
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return nil, remoteFailure("send remote request", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		_ = resp.Body.Close()
		return nil, failure("send remote request", ErrRemoteFailed, "HTTP status "+strconv.Itoa(resp.StatusCode), nil)
	}
	if resp.ContentLength > c.policy.MaxFileSize {
		_ = resp.Body.Close()
		return nil, failure("read remote response", ErrLimitExceeded, "content length", nil)
	}
	return resp, nil
}

// ProbeSize sends HEAD and returns the Content-Length and whether it is known.
func (c *RemoteClient) ProbeSize(ctx context.Context, rawURL string) (int64, bool, error) {
	resp, err := c.request(ctx, http.MethodHead, rawURL)
	if err != nil {
		return 0, false, err
	}
	defer resp.Body.Close()
	return resp.ContentLength, resp.ContentLength >= 0, nil
}

// Open gets a remote file as in STS\ZipStream\Models\HttpFile::buildReadableStream.
// The caller closes the response body. Reading beyond MaxFileSize returns ErrLimitExceeded.
func (c *RemoteClient) Open(ctx context.Context, rawURL string) (io.ReadCloser, int64, bool, error) {
	resp, err := c.request(ctx, http.MethodGet, rawURL)
	if err != nil {
		return nil, 0, false, err
	}
	return &remoteBody{body: resp.Body, remaining: c.policy.MaxFileSize}, resp.ContentLength, resp.ContentLength >= 0, nil
}

type remoteBody struct {
	body      io.ReadCloser
	remaining int64
	exceeded  bool
}

func (b *remoteBody) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if b.exceeded {
		return 0, failure("read remote response", ErrLimitExceeded, "body size", nil)
	}
	if b.remaining == 0 {
		var overflow [1]byte
		n, err := b.body.Read(overflow[:])
		if n > 0 {
			b.exceeded = true
			return 0, failure("read remote response", ErrLimitExceeded, "body size", nil)
		}
		return 0, remoteReadError(err)
	}
	n, err := b.body.Read(p[:min(int64(len(p)), b.remaining)])
	b.remaining -= int64(n)
	return n, remoteReadError(err)
}

func remoteReadError(err error) error {
	if err == nil || err == io.EOF {
		return err
	}
	return remoteFailure("read remote response", err)
}

func (b *remoteBody) Close() error {
	if err := b.body.Close(); err != nil {
		return remoteFailure("close remote response", err)
	}
	return nil
}

// CheckURL validates a PHP HttpFile URL against the client's policy without
// a network request. DNS targets are checked independently at connection time.
func (c *RemoteClient) CheckURL(rawURL string) (*url.URL, error) {
	return ValidateRemoteURL(rawURL, c.policy)
}
