package updater

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Scluzlep/musicfox-gui/internal/config"
)

const maxChecksumsBytes = 128 << 10

var (
	maxArchiveEntries    = 4096
	maxArchiveEntryBytes = int64(256 << 20)
	maxArchiveTotalBytes = int64(768 << 20)
)

const (
	RepoOwner       = "Scluzlep"
	RepoName        = "musicfox-gui"
	ReleasesPageURL = "https://github.com/Scluzlep/musicfox-gui/releases"

	latestReleaseAPIURL   = "https://api.github.com/repos/" + RepoOwner + "/" + RepoName + "/releases/latest"
	releasesListAPIURL    = "https://api.github.com/repos/" + RepoOwner + "/" + RepoName + "/releases?per_page=10"
	checkHeaderTimeout    = 8 * time.Second
	downloadHeaderTimeout = 12 * time.Second
	progressInterval      = 80 * time.Millisecond
)

var (
	proxyMetadataTimeout = 12 * time.Second
	proxyHeaderTimeout   = 12 * time.Second
	downloadStallTimeout = 20 * time.Second

	updateDirMu      sync.RWMutex
	customUpdateDir  string
)

// SetDownloadDir overrides the staging directory used by DownloadAsset (used on Android so FileProvider can share updates).
func SetDownloadDir(dir string) {
	updateDirMu.Lock()
	customUpdateDir = strings.TrimSpace(dir)
	updateDirMu.Unlock()
}

func resolveUpdateDir() string {
	updateDirMu.RLock()
	d := customUpdateDir
	updateDirMu.RUnlock()
	if d != "" {
		return filepath.Clean(d)
	}
	return filepath.Join(os.TempDir(), "musicfox-update")
}

// ReleaseInfo describes a GitHub release and its selected downloadable asset.
type ReleaseInfo struct {
	TagName      string
	Name         string
	Body         string
	HTMLURL      string
	AssetName    string
	AssetURL     string
	AssetSize    int64
	AssetSHA256  string
	ChecksumsURL string
	ViaProxy     string
}

// DownloadProgress reports streaming download progress.
type DownloadProgress struct {
	Downloaded int64
	Total      int64
	Percent    float32
	ViaProxy   string
}

// DetectProxyURL resolves the active proxy URL from the platform settings first,
// then falls back to extraEnvProxy and standard proxy environment variables.
func DetectProxyURL(extraEnvProxy string) string {
	if p := readSystemProxyURL(); p != "" {
		return p
	}
	candidates := []string{
		extraEnvProxy,
		os.Getenv("HTTPS_PROXY"),
		os.Getenv("https_proxy"),
		os.Getenv("HTTP_PROXY"),
		os.Getenv("http_proxy"),
		os.Getenv("ALL_PROXY"),
		os.Getenv("all_proxy"),
	}
	for _, c := range candidates {
		if normalized := parseProxyServer(c); normalized != "" {
			return normalized
		}
	}
	return ""
}

func parseProxyServer(raw string) string {
	return config.ParseProxyServer(raw)
}

// CompareVersions compares two semantic version strings (ignoring leading 'v'/'V' and '+build').
// Returns -1 if v1 < v2, 0 if v1 == v2, and 1 if v1 > v2.
func CompareVersions(v1, v2 string) int {
	c1, p1 := parseVersion(v1)
	c2, p2 := parseVersion(v2)

	maxLen := len(c1)
	if len(c2) > maxLen {
		maxLen = len(c2)
	}
	for i := 0; i < maxLen; i++ {
		var a, b int
		if i < len(c1) {
			a = c1[i]
		}
		if i < len(c2) {
			b = c2[i]
		}
		if a < b {
			return -1
		}
		if a > b {
			return 1
		}
	}

	if p1 == "" && p2 == "" {
		return 0
	}
	if p1 == "" {
		return 1
	}
	if p2 == "" {
		return -1
	}
	return comparePreRelease(p1, p2)
}

func parseVersion(v string) (core []int, pre string) {
	v = strings.TrimSpace(v)
	v = strings.TrimPrefix(v, "v")
	v = strings.TrimPrefix(v, "V")
	if idx := strings.IndexByte(v, '+'); idx >= 0 {
		v = v[:idx]
	}
	if idx := strings.IndexByte(v, '-'); idx >= 0 {
		pre = v[idx+1:]
		v = v[:idx]
	}
	if v == "" {
		return nil, pre
	}
	parts := strings.Split(v, ".")
	core = make([]int, len(parts))
	for i, part := range parts {
		n, err := strconv.Atoi(strings.TrimSpace(part))
		if err == nil && n >= 0 {
			core[i] = n
		}
	}
	return core, pre
}

func comparePreRelease(p1, p2 string) int {
	a := strings.Split(p1, ".")
	b := strings.Split(p2, ".")
	limit := min(len(a), len(b))
	for i := 0; i < limit; i++ {
		if a[i] == b[i] {
			continue
		}
		n1, err1 := strconv.Atoi(a[i])
		n2, err2 := strconv.Atoi(b[i])
		switch {
		case err1 == nil && err2 == nil:
			if n1 < n2 {
				return -1
			}
			return 1
		case err1 == nil:
			return -1
		case err2 == nil:
			return 1
		default:
			if a[i] < b[i] {
				return -1
			}
			return 1
		}
	}
	if len(a) < len(b) {
		return -1
	}
	if len(a) > len(b) {
		return 1
	}
	return 0
}

type githubRelease struct {
	TagName    string        `json:"tag_name"`
	Name       string        `json:"name"`
	Body       string        `json:"body"`
	HTMLURL    string        `json:"html_url"`
	Draft      bool          `json:"draft"`
	Prerelease bool          `json:"prerelease"`
	Assets     []githubAsset `json:"assets"`
}

type githubAsset struct {
	Name               string `json:"name"`
	BrowserDownloadURL string `json:"browser_download_url"`
	Size               int64  `json:"size"`
	Digest             string `json:"digest"`
}

// CheckLatest checks GitHub for the latest release, trying any detected proxy first
// and automatically falling back to a direct connection if the proxy attempt fails.
func CheckLatest(ctx context.Context, currentVersion string, isPortable bool, fallbackProxy string) (*ReleaseInfo, bool, error) {
	return checkLatestFromURL(ctx, latestReleaseAPIURL, currentVersion, isPortable, fallbackProxy)
}

func checkLatestFromURL(ctx context.Context, apiURL, currentVersion string, isPortable bool, fallbackProxy string) (*ReleaseInfo, bool, error) {
	if err := validateUpdateURL(apiURL, isLoopbackURL(apiURL)); err != nil {
		return nil, false, err
	}
	var rel githubRelease
	var usedVia string

	err := doWithProxyFallback(ctx, DetectProxyURL(fallbackProxy), checkHeaderTimeout, apiURL, func(attemptCtx context.Context, client *http.Client, via string, isProxy bool) error {
		reqCtx := attemptCtx
		if isProxy {
			var cancel context.CancelFunc
			reqCtx, cancel = context.WithTimeout(attemptCtx, proxyMetadataTimeout)
			defer cancel()
		}
		req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, apiURL, nil)
		if err != nil {
			return err
		}
		req.Header.Set("Accept", "application/vnd.github+json")
		req.Header.Set("User-Agent", RepoName+"-updater")

		resp, err := client.Do(req)
		if err != nil {
			return err
		}
		defer resp.Body.Close()

		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return fmt.Errorf("release check HTTP %d", resp.StatusCode)
		}

		var decoded githubRelease
		if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&decoded); err != nil {
			return fmt.Errorf("decode release response: %w", err)
		}
		if strings.TrimSpace(decoded.TagName) == "" {
			return errors.New("release response missing tag_name")
		}
		rel = decoded
		usedVia = via
		return nil
	})
	if err != nil {
		return nil, false, err
	}

	asset := selectReleaseAsset(rel.Assets, isPortable)
	var checksumsURL string
	for _, a := range rel.Assets {
		if strings.EqualFold(strings.TrimSpace(a.Name), "SHA256SUMS.txt") {
			checksumsURL = strings.TrimSpace(a.BrowserDownloadURL)
			break
		}
	}
	info := &ReleaseInfo{
		TagName:      rel.TagName,
		Name:         rel.Name,
		Body:         rel.Body,
		HTMLURL:      rel.HTMLURL,
		AssetName:    asset.Name,
		AssetURL:     asset.BrowserDownloadURL,
		AssetSize:    asset.Size,
		AssetSHA256:  normalizeSHA256(asset.Digest),
		ChecksumsURL: checksumsURL,
		ViaProxy:     usedVia,
	}
	if !isLoopbackURL(apiURL) {
		if info.AssetURL != "" {
			if err := validateUpdateURL(info.AssetURL, false); err != nil {
				return nil, false, fmt.Errorf("invalid release asset URL: %w", err)
			}
		}
		if info.ChecksumsURL != "" {
			if err := validateUpdateURL(info.ChecksumsURL, false); err != nil {
				return nil, false, fmt.Errorf("invalid checksums URL: %w", err)
			}
		}
	}
	if info.HTMLURL == "" {
		info.HTMLURL = ReleasesPageURL
	}
	hasUpdate := CompareVersions(info.TagName, currentVersion) > 0
	return info, hasUpdate, nil
}

// DownloadAsset downloads the release asset into the staging directory,
// trying any detected proxy first and falling back to a direct connection with a clean .part file.
func DownloadAsset(ctx context.Context, info ReleaseInfo, fallbackProxy string, onProgress func(DownloadProgress)) (string, error) {
	if strings.TrimSpace(info.AssetURL) == "" {
		return "", errors.New("release asset URL is empty")
	}
	safeName, err := sanitizeAssetFileName(info.AssetName, info.AssetURL)
	if err != nil {
		return "", err
	}
	expectedSHA256, err := resolveExpectedSHA256(ctx, info, safeName, fallbackProxy)
	if err != nil {
		return "", err
	}

	updateDir := resolveUpdateDir()
	if err := os.MkdirAll(updateDir, 0o755); err != nil {
		return "", fmt.Errorf("create update directory: %w", err)
	}
	finalPath := filepath.Join(updateDir, safeName)
	partPath := finalPath + ".part"

	err = doWithProxyFallback(ctx, DetectProxyURL(fallbackProxy), downloadHeaderTimeout, info.AssetURL, func(attemptCtx context.Context, client *http.Client, via string, isProxy bool) error {
		return downloadAttempt(attemptCtx, client, via, isProxy, info, safeName, expectedSHA256, partPath, finalPath, onProgress)
	})
	if err != nil {
		return "", err
	}
	return finalPath, nil
}

type idleTimeoutReader struct {
	rc        io.ReadCloser
	timeout   time.Duration
	onStall   func()
	closeOnce sync.Once
}

func newIdleTimeoutReader(rc io.ReadCloser, timeout time.Duration, onStall func()) *idleTimeoutReader {
	return &idleTimeoutReader{
		rc:      rc,
		timeout: timeout,
		onStall: onStall,
	}
}

func (r *idleTimeoutReader) Read(p []byte) (int, error) {
	var timer *time.Timer
	if r.timeout > 0 {
		timer = time.AfterFunc(r.timeout, func() {
			if r.onStall != nil {
				r.onStall()
			}
			_ = r.Close()
		})
	}
	n, err := r.rc.Read(p)
	if timer != nil {
		timer.Stop()
	}
	return n, err
}

func (r *idleTimeoutReader) Close() error {
	var err error
	r.closeOnce.Do(func() {
		err = r.rc.Close()
	})
	return err
}

func downloadAttempt(
	ctx context.Context,
	client *http.Client,
	via string,
	isProxy bool,
	info ReleaseInfo,
	safeName string,
	expectedSHA256 string,
	partPath string,
	finalPath string,
	onProgress func(DownloadProgress),
) error {
	_ = os.Remove(partPath)

	attemptCtx, attemptCancel := context.WithCancel(ctx)
	defer attemptCancel()

	req, err := http.NewRequestWithContext(attemptCtx, http.MethodGet, info.AssetURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", RepoName+"-updater")

	var headerTimedOut atomic.Bool
	var headerTimer *time.Timer
	if isProxy && proxyHeaderTimeout > 0 {
		headerTimer = time.AfterFunc(proxyHeaderTimeout, func() {
			headerTimedOut.Store(true)
			attemptCancel()
		})
	}

	resp, err := client.Do(req)
	if headerTimer != nil {
		headerTimer.Stop()
	}
	if err != nil {
		if headerTimedOut.Load() && ctx.Err() == nil {
			return context.DeadlineExceeded
		}
		return err
	}
	if headerTimedOut.Load() {
		_ = resp.Body.Close()
		return context.DeadlineExceeded
	}

	body := newIdleTimeoutReader(resp.Body, downloadStallTimeout, attemptCancel)
	defer body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("download HTTP %d", resp.StatusCode)
	}

	f, err := os.OpenFile(partPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return fmt.Errorf("open part file: %w", err)
	}
	cleanupPart := func() {
		_ = f.Close()
		_ = os.Remove(partPath)
	}

	total := info.AssetSize
	if total <= 0 && resp.ContentLength > 0 {
		total = resp.ContentLength
	}

	buf := make([]byte, 32*1024)
	var downloaded int64
	lastReport := time.Time{}
	hasher := sha256.New()
	dst := io.MultiWriter(f, hasher)

	emitProgress := func(force bool) {
		if onProgress == nil {
			return
		}
		now := time.Now()
		if !force && !lastReport.IsZero() && now.Sub(lastReport) < progressInterval {
			return
		}
		lastReport = now
		var pct float32
		if total > 0 {
			pct = float32(downloaded) * 100 / float32(total)
			if pct > 100 {
				pct = 100
			}
		}
		onProgress(DownloadProgress{
			Downloaded: downloaded,
			Total:      total,
			Percent:    pct,
			ViaProxy:   via,
		})
	}

	for {
		n, readErr := body.Read(buf)
		if n > 0 {
			if _, wErr := dst.Write(buf[:n]); wErr != nil {
				cleanupPart()
				return fmt.Errorf("write part file: %w", wErr)
			}
			downloaded += int64(n)
			emitProgress(false)
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			cleanupPart()
			return fmt.Errorf("read download stream: %w", readErr)
		}
	}

	if err := f.Close(); err != nil {
		_ = os.Remove(partPath)
		return fmt.Errorf("close part file: %w", err)
	}

	if info.AssetSize > 0 && downloaded != info.AssetSize {
		_ = os.Remove(partPath)
		return fmt.Errorf("downloaded size mismatch: got %d, want %d", downloaded, info.AssetSize)
	}
	if expectedSHA256 != "" {
		gotSHA := hex.EncodeToString(hasher.Sum(nil))
		if !strings.EqualFold(gotSHA, expectedSHA256) {
			_ = os.Remove(partPath)
			return fmt.Errorf("sha256 checksum mismatch for %s: got %s, want %s", safeName, gotSHA, expectedSHA256)
		}
	}
	if err := verifyAssetMagic(partPath, safeName); err != nil {
		_ = os.Remove(partPath)
		return err
	}

	emitProgress(true)

	_ = os.Remove(finalPath)
	if err := os.Rename(partPath, finalPath); err != nil {
		_ = os.Remove(partPath)
		return fmt.Errorf("finalize download: %w", err)
	}
	return nil
}

func sanitizeAssetFileName(assetName, assetURL string) (string, error) {
	name := strings.TrimSpace(assetName)
	if name == "" {
		if u, err := url.Parse(assetURL); err == nil {
			name = path.Base(u.Path)
		}
	}
	name = strings.ReplaceAll(name, "\\", "/")
	name = path.Base(name)
	name = strings.TrimSpace(name)
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, ":\x00") {
		return "", fmt.Errorf("invalid asset file name: %q", assetName)
	}
	return name, nil
}

func verifyAssetMagic(filePath, fileName string) error {
	f, err := os.Open(filePath)
	if err != nil {
		return fmt.Errorf("verify magic open: %w", err)
	}
	defer f.Close()

	var header [8]byte
	n, err := io.ReadFull(f, header[:])
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) {
		return fmt.Errorf("verify magic read: %w", err)
	}

	lower := strings.ToLower(fileName)
	switch {
	case strings.HasSuffix(lower, ".exe"):
		if n < 2 || header[0] != 'M' || header[1] != 'Z' {
			return errors.New("invalid executable magic header (expected MZ)")
		}
	case strings.HasSuffix(lower, ".zip"), strings.HasSuffix(lower, ".apk"):
		if n < 4 || header[0] != 'P' || header[1] != 'K' || header[2] != 0x03 || header[3] != 0x04 {
			return errors.New("invalid archive magic header (expected PK\\x03\\x04)")
		}
	case strings.HasSuffix(lower, ".tar.gz"), strings.HasSuffix(lower, ".tgz"):
		if n < 2 || header[0] != 0x1f || header[1] != 0x8b {
			return errors.New("invalid gzip magic header (expected 1f 8b)")
		}
	case strings.HasSuffix(lower, ".deb"):
		if n < 8 || string(header[:8]) != "!<arch>\n" {
			return errors.New("invalid deb archive magic header (expected !<arch>\\n)")
		}
	}
	return nil
}

func isLoopbackURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (!strings.EqualFold(u.Scheme, "http") && !strings.EqualFold(u.Scheme, "https")) {
		return false
	}
	host := strings.TrimSpace(u.Hostname())
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func isAllowedGitHubHost(host string) bool {
	h := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), ".")
	if h == "" {
		return false
	}
	return h == "api.github.com" ||
		h == "github.com" ||
		h == "githubusercontent.com" ||
		strings.HasSuffix(h, ".githubusercontent.com") ||
		h == "githubassets.com" ||
		strings.HasSuffix(h, ".githubassets.com")
}

func validateUpdateURL(raw string, allowLoopbackHTTP bool) error {
	trimmed := strings.TrimSpace(raw)
	u, err := url.Parse(trimmed)
	if err != nil || u.Scheme == "" || u.Hostname() == "" {
		return fmt.Errorf("invalid update URL: %q", raw)
	}
	if isLoopbackURL(trimmed) {
		if !allowLoopbackHTTP {
			return fmt.Errorf("loopback update URL rejected: %q", raw)
		}
		return nil
	}
	if !strings.EqualFold(u.Scheme, "https") {
		return fmt.Errorf("non-https update URL rejected: %q", raw)
	}
	if !isAllowedGitHubHost(u.Hostname()) {
		return fmt.Errorf("untrusted update host %q", u.Hostname())
	}
	return nil
}

func newRedirectChecker(initialURL string) func(req *http.Request, via []*http.Request) error {
	allowLoopbackHTTP := isLoopbackURL(initialURL)
	return func(req *http.Request, via []*http.Request) error {
		if len(via) >= 10 {
			return errors.New("stopped after 10 redirects")
		}
		for _, prev := range via {
			if strings.EqualFold(prev.URL.Scheme, "https") && !strings.EqualFold(req.URL.Scheme, "https") {
				return fmt.Errorf("refusing https to %s downgrade redirect", req.URL.Scheme)
			}
		}
		return validateUpdateURL(req.URL.String(), allowLoopbackHTTP)
	}
}

func normalizeSHA256(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	s = strings.TrimPrefix(s, "sha256:")
	if len(s) != 64 {
		return ""
	}
	if _, err := hex.DecodeString(s); err != nil {
		return ""
	}
	return s
}

func parseSHA256Sums(data []byte, fileName string) (string, error) {
	scanner := bufio.NewScanner(bytes.NewReader(data))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		sepIdx := strings.IndexAny(line, " \t")
		if sepIdx <= 0 {
			continue
		}
		hashHex := normalizeSHA256(line[:sepIdx])
		if hashHex == "" {
			continue
		}
		namePart := strings.TrimSpace(line[sepIdx+1:])
		namePart = strings.TrimPrefix(namePart, "*")
		namePart = strings.TrimPrefix(namePart, "./")
		if namePart == fileName {
			return hashHex, nil
		}
	}
	if err := scanner.Err(); err != nil {
		return "", fmt.Errorf("parse SHA256SUMS.txt: %w", err)
	}
	return "", fmt.Errorf("sha256 checksum for %q not found in SHA256SUMS.txt", fileName)
}

func resolveExpectedSHA256(ctx context.Context, info ReleaseInfo, safeName, fallbackProxy string) (string, error) {
	assetLoopback := isLoopbackURL(info.AssetURL)
	if err := validateUpdateURL(info.AssetURL, assetLoopback); err != nil {
		return "", err
	}
	if directHash := normalizeSHA256(info.AssetSHA256); directHash != "" {
		return directHash, nil
	}
	csURL := strings.TrimSpace(info.ChecksumsURL)
	if csURL == "" {
		if assetLoopback {
			return "", nil
		}
		return "", errors.New("refusing unverified update download: missing SHA256 checksum")
	}
	allowChecksumsLoopback := assetLoopback && isLoopbackURL(csURL)
	if err := validateUpdateURL(csURL, allowChecksumsLoopback); err != nil {
		return "", fmt.Errorf("invalid checksums URL: %w", err)
	}
	var sumBytes []byte
	err := doWithProxyFallback(ctx, DetectProxyURL(fallbackProxy), checkHeaderTimeout, csURL, func(attemptCtx context.Context, client *http.Client, _ string, isProxy bool) error {
		reqCtx := attemptCtx
		if isProxy {
			var cancel context.CancelFunc
			reqCtx, cancel = context.WithTimeout(attemptCtx, proxyMetadataTimeout)
			defer cancel()
		}
		req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, csURL, nil)
		if err != nil {
			return err
		}
		req.Header.Set("User-Agent", RepoName+"-updater")
		resp, err := client.Do(req)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return fmt.Errorf("checksums fetch HTTP %d", resp.StatusCode)
		}
		data, err := io.ReadAll(io.LimitReader(resp.Body, maxChecksumsBytes+1))
		if err != nil {
			return fmt.Errorf("read SHA256SUMS.txt: %w", err)
		}
		if len(data) > maxChecksumsBytes {
			return fmt.Errorf("SHA256SUMS.txt exceeds max size %d bytes", maxChecksumsBytes)
		}
		sumBytes = data
		return nil
	})
	if err != nil {
		return "", err
	}
	return parseSHA256Sums(sumBytes, safeName)
}

func doWithProxyFallback(
	ctx context.Context,
	proxyRaw string,
	headerTimeout time.Duration,
	initialURL string,
	fn func(attemptCtx context.Context, client *http.Client, via string, isProxy bool) error,
) error {
	redirectFn := newRedirectChecker(initialURL)
	var proxyErr error
	if proxyRaw != "" {
		if u, err := url.Parse(proxyRaw); err == nil && u.Scheme != "" && u.Host != "" {
			proxyTransport := &http.Transport{
				Proxy:                 http.ProxyURL(u),
				DialContext:           (&net.Dialer{Timeout: 5 * time.Second}).DialContext,
				TLSHandshakeTimeout:   6 * time.Second,
				ResponseHeaderTimeout: headerTimeout,
			}
			defer proxyTransport.CloseIdleConnections()
			client := &http.Client{
				Transport:     proxyTransport,
				CheckRedirect: redirectFn,
			}
			proxyErr = fn(ctx, client, "代理 ("+u.Host+")", true)
			if proxyErr == nil {
				return nil
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
		}
	}

	directTransport := &http.Transport{
		Proxy:                 nil,
		DialContext:           (&net.Dialer{Timeout: 8 * time.Second}).DialContext,
		TLSHandshakeTimeout:   6 * time.Second,
		ResponseHeaderTimeout: headerTimeout,
	}
	defer directTransport.CloseIdleConnections()
	directClient := &http.Client{
		Transport:     directTransport,
		CheckRedirect: redirectFn,
	}
	if err := fn(ctx, directClient, "直连", false); err != nil {
		if proxyErr != nil {
			return fmt.Errorf("proxy failed (%v); direct failed: %w", proxyErr, err)
		}
		return err
	}
	return nil
}
