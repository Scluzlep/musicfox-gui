package config

import (
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"path/filepath"
	"sync"
)

type savedCookie struct {
	URL     string         `json:"url"`
	Cookies []*http.Cookie `json:"cookies"`
}

// PersistentCookieJar wraps standard net/http/cookiejar.Jar and persists cookies for music.163.com.
type PersistentCookieJar struct {
	mu   sync.Mutex
	jar  *cookiejar.Jar
	path string
	urls []string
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
		jar:  jar,
		path: filepath.Join(dir, "cookies.json"),
		urls: defaultCookieURLs,
	}
	p.load()
	return p, nil
}

func (p *PersistentCookieJar) SetCookies(u *url.URL, cookies []*http.Cookie) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.jar.SetCookies(u, cookies)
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
	u, _ := url.Parse("https://music.163.com")
	for _, c := range p.jar.Cookies(u) {
		if c.Name == "MUSIC_U" && c.Value != "" {
			return true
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
	for _, entry := range entries {
		u, err := url.Parse(entry.URL)
		if err != nil || len(entry.Cookies) == 0 {
			continue
		}
		p.jar.SetCookies(u, entry.Cookies)
	}
}

func (p *PersistentCookieJar) saveLocked() {
	entries := make([]savedCookie, 0, len(p.urls))
	for _, rawURL := range p.urls {
		u, err := url.Parse(rawURL)
		if err != nil {
			continue
		}
		cookies := p.jar.Cookies(u)
		if len(cookies) > 0 {
			entries = append(entries, savedCookie{
				URL:     rawURL,
				Cookies: cookies,
			})
		}
	}
	if len(entries) == 0 {
		return
	}
	data, err := json.MarshalIndent(entries, "", "  ")
	if err != nil {
		return
	}
	tmp := p.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return
	}
	if err := os.Rename(tmp, p.path); err != nil {
		_ = os.Remove(p.path)
		_ = os.Rename(tmp, p.path)
	}
}
