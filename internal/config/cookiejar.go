package config

import (
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type savedCookie struct {
	URL     string         `json:"url"`
	Cookies []*http.Cookie `json:"cookies"`
}

type storedCookie struct {
	originURL string
	cookie    *http.Cookie
}

// PersistentCookieJar wraps standard net/http/cookiejar.Jar and persists cookies with full metadata.
type PersistentCookieJar struct {
	mu     sync.Mutex
	jar    *cookiejar.Jar
	path   string
	urls   []string
	stored map[string]storedCookie
}

var defaultCookieURLs = []string{
	"https://music.163.com",
	"https://interface.music.163.com",
}

func NewPersistentCookieJar() (*PersistentCookieJar, error) {
	dir, err := DataDir()
	if err != nil {
		return nil, err
	}
	jar, err := cookiejar.New(nil)
	if err != nil {
		return nil, err
	}
	p := &PersistentCookieJar{
		jar:    jar,
		path:   filepath.Join(dir, "cookies.json"),
		urls:   defaultCookieURLs,
		stored: make(map[string]storedCookie),
	}
	p.load()
	return p, nil
}

func cookieStorageKey(u *url.URL, c *http.Cookie) string {
	domain := strings.ToLower(strings.TrimSpace(c.Domain))
	if domain == "" {
		if u != nil {
			domain = strings.ToLower(u.Hostname()) + "|host"
		}
	} else {
		domain = "." + strings.TrimPrefix(domain, ".")
	}
	path := c.Path
	if path == "" {
		path = "/"
	}
	return domain + "|" + path + "|" + c.Name
}

func cloneNormalizedCookie(c *http.Cookie, now time.Time) (*http.Cookie, bool) {
	if c == nil || c.Name == "" {
		return nil, false
	}
	if c.MaxAge < 0 {
		return nil, false
	}
	cp := *c
	if cp.MaxAge > 0 {
		cp.Expires = now.Add(time.Duration(cp.MaxAge) * time.Second)
		cp.MaxAge = 0
	}
	if !cp.Expires.IsZero() && !cp.Expires.After(now) {
		return nil, false
	}
	if cp.Path == "" {
		cp.Path = "/"
	}
	return &cp, true
}

func (p *PersistentCookieJar) SetCookies(u *url.URL, cookies []*http.Cookie) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if u == nil {
		p.jar.SetCookies(u, cookies)
		p.saveLocked()
		return
	}
	now := time.Now()
	origin := u.Scheme + "://" + u.Host
	if origin == "://" {
		origin = u.String()
	}
	jarBatch := make([]*http.Cookie, 0, len(cookies))
	for _, c := range cookies {
		if c == nil || c.Name == "" {
			continue
		}
		jarCopy := *c
		if jarCopy.Path == "" {
			jarCopy.Path = "/"
		}
		jarBatch = append(jarBatch, &jarCopy)

		key := cookieStorageKey(u, c)
		cp, valid := cloneNormalizedCookie(c, now)
		if !valid {
			delete(p.stored, key)
			continue
		}
		p.stored[key] = storedCookie{
			originURL: origin,
			cookie:    cp,
		}
	}
	if len(jarBatch) > 0 {
		p.jar.SetCookies(u, jarBatch)
	}
	p.saveLocked()
}

func (p *PersistentCookieJar) Cookies(u *url.URL) []*http.Cookie {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.jar.Cookies(u)
}

func (p *PersistentCookieJar) HasMusicU() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, rawURL := range p.urls {
		u, err := url.Parse(rawURL)
		if err != nil {
			continue
		}
		for _, c := range p.jar.Cookies(u) {
			if c.Name == "MUSIC_U" && c.Value != "" {
				return true
			}
		}
	}
	return false
}

func (p *PersistentCookieJar) Clear() {
	p.mu.Lock()
	defer p.mu.Unlock()
	jar, err := cookiejar.New(nil)
	if err == nil {
		p.jar = jar
	}
	p.stored = make(map[string]storedCookie)
	_ = os.Remove(p.path)
}

func (p *PersistentCookieJar) SaveNow() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.saveLocked()
}

func (p *PersistentCookieJar) load() {
	data, err := os.ReadFile(p.path)
	if err != nil {
		return
	}
	var entries []savedCookie
	if err := json.Unmarshal(data, &entries); err != nil {
		return
	}
	now := time.Now()
	for _, entry := range entries {
		u, err := url.Parse(entry.URL)
		if err != nil || len(entry.Cookies) == 0 {
			continue
		}
		validCookies := make([]*http.Cookie, 0, len(entry.Cookies))
		for _, c := range entry.Cookies {
			cp, ok := cloneNormalizedCookie(c, now)
			if !ok {
				continue
			}
			validCookies = append(validCookies, cp)
			p.stored[cookieStorageKey(u, cp)] = storedCookie{
				originURL: entry.URL,
				cookie:    cp,
			}
		}
		if len(validCookies) > 0 {
			p.jar.SetCookies(u, validCookies)
		}
	}
}

func (p *PersistentCookieJar) saveLocked() {
	now := time.Now()
	byURL := make(map[string][]*http.Cookie)
	var urlOrder []string

	for key, sc := range p.stored {
		if sc.cookie == nil || (!sc.cookie.Expires.IsZero() && !sc.cookie.Expires.After(now)) {
			delete(p.stored, key)
			continue
		}
		origin := sc.originURL
		if origin == "" {
			origin = p.urls[0]
		}
		if _, exists := byURL[origin]; !exists {
			urlOrder = append(urlOrder, origin)
		}
		cp := *sc.cookie
		byURL[origin] = append(byURL[origin], &cp)
	}

	if len(byURL) == 0 {
		_ = os.Remove(p.path)
		return
	}

	entries := make([]savedCookie, 0, len(urlOrder))
	for _, origin := range urlOrder {
		entries = append(entries, savedCookie{
			URL:     origin,
			Cookies: byURL[origin],
		})
	}

	data, err := json.MarshalIndent(entries, "", "  ")
	if err != nil {
		return
	}
	_ = WriteBytesAtomic(p.path, data)
}
