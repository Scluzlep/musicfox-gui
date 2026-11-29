package config

import (
	"net/http"
	"net/url"
	"os"
	"strings"
)

var proxyEnvKeys = []string{
	"HTTPS_PROXY",
	"https_proxy",
	"HTTP_PROXY",
	"http_proxy",
	"ALL_PROXY",
	"all_proxy",
}

var initialProxyEnv = captureInitialProxyEnv()

func captureInitialProxyEnv() map[string]string {
	m := make(map[string]string, len(proxyEnvKeys))
	for _, k := range proxyEnvKeys {
		if v := strings.TrimSpace(os.Getenv(k)); v != "" {
			m[k] = v
		}
	}
	return m
}

// ParseProxyServer normalizes a Windows Internet Settings ProxyServer value or proxy URL
// for net/http.Transport, preferring https -> http -> socks5 and ignoring unsupported socks4.
func ParseProxyServer(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if !strings.Contains(raw, "=") {
		return normalizeSingleProxy(raw, "")
	}

	candidates := make(map[string]string)
	for _, part := range strings.Split(raw, ";") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		k, v, ok := strings.Cut(part, "=")
		if !ok {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(k))
		val := strings.TrimSpace(v)
		if val == "" {
			continue
		}
		defaultScheme := ""
		switch key {
		case "https", "http":
			// Windows ProxyServer keys specify target traffic protocol, defaulting to HTTP CONNECT proxies.
			defaultScheme = "http"
		case "socks", "socks5", "socks5h":
			defaultScheme = "socks5"
		case "socks4", "socks4a":
			continue
		default:
			continue
		}
		if normalized := normalizeSingleProxy(val, defaultScheme); normalized != "" {
			candidates[key] = normalized
		}
	}

	for _, pref := range []string{"https", "http", "socks5", "socks5h", "socks"} {
		if p := candidates[pref]; p != "" {
			return p
		}
	}
	return ""
}

func normalizeSingleProxy(val, defaultScheme string) string {
	val = strings.TrimSpace(val)
	if val == "" {
		return ""
	}
	lower := strings.ToLower(val)
	if strings.HasPrefix(lower, "socks4://") || strings.HasPrefix(lower, "socks4a://") {
		return ""
	}
	if !strings.Contains(val, "://") {
		scheme := defaultScheme
		if scheme == "" {
			scheme = "http"
		}
		val = scheme + "://" + val
	}
	u, err := url.Parse(val)
	if err != nil || u.Host == "" {
		return ""
	}
	scheme := strings.ToLower(u.Scheme)
	switch scheme {
	case "socks4", "socks4a":
		return ""
	case "socks":
		u.Scheme = "socks5"
	case "http", "https", "socks5", "socks5h":
		u.Scheme = scheme
	default:
		return ""
	}
	return u.String()
}

// InitialProxyURL returns the first valid proxy URL captured from the process environment at startup.
func InitialProxyURL() string {
	for _, k := range proxyEnvKeys {
		if raw := initialProxyEnv[k]; raw != "" {
			if p := ParseProxyServer(raw); p != "" {
				return p
			}
		}
	}
	return ""
}

// SystemProxyForRequest resolves the active system or startup proxy dynamically for http.Transport.Proxy.
func SystemProxyForRequest(_ *http.Request) (*url.URL, error) {
	p := ResolveSystemProxyURL()
	if p == "" {
		return nil, nil
	}
	return url.Parse(p)
}
