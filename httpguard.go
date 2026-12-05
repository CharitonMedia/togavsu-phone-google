package phonegoogle

import (
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
)

// googleHostSuffixes are production Google API hosts. Tests must never reach them
// (MOD-GOO-04); GuardedClient refuses any request whose host matches.
var googleHostSuffixes = []string{
	"googleapis.com",
	"google.com",
	"googleusercontent.com",
	"gstatic.com",
	"gcp.google",
	"appspot.com",
}

// GuardedClient is for tests only and permits loopback requests only.
func GuardedClient(base *http.Client) *http.Client {
	if base == nil {
		base = &http.Client{}
	}
	inner := base.Transport
	if inner == nil {
		inner = http.DefaultTransport
	}
	return &http.Client{
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if err := refuseGoogleHost(req.URL); err != nil {
				return err
			}
			if !IsLoopbackHost(req.URL.Hostname()) {
				return fmt.Errorf("test client requires loopback")
			}
			if base.CheckRedirect != nil {
				return base.CheckRedirect(req, via)
			}
			if len(via) >= ten {
				return fmt.Errorf("stopped after %d redirects", ten)
			}
			return nil
		},
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			if err := refuseGoogleHost(req.URL); err != nil {
				return nil, err
			}
			if !IsLoopbackHost(req.URL.Hostname()) {
				return nil, fmt.Errorf("test client requires loopback")
			}
			return inner.RoundTrip(req)
		}),
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func refuseGoogleHost(u *url.URL) error {
	if u == nil {
		return fmt.Errorf("phone-google: missing URL")
	}
	host := strings.ToLower(u.Hostname())
	if host == "" {
		return fmt.Errorf("phone-google: missing host")
	}
	for _, suf := range googleHostSuffixes {
		if host == suf || strings.HasSuffix(host, "."+suf) {
			return fmt.Errorf("phone-google: refusing Google host %q (MOD-GOO-04)", host)
		}
	}
	return nil
}

// IsLoopbackHost reports whether host is a local test address.
func IsLoopbackHost(host string) bool {
	host = strings.ToLower(strings.TrimSpace(host))
	if host == "localhost" || host == "127.0.0.1" || host == "::1" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
