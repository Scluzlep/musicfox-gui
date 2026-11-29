//go:build windows

package updater

import (
	"archive/zip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"github.com/Scluzlep/musicfox-gui/internal/config"
)

const (
	RepoOwner       = "Scluzlep"
	RepoName        = "musicfox-gui"
	ReleasesPageURL = "https://github.com/Scluzlep/musicfox-gui/releases"

	latestReleaseAPIURL   = "https://api.github.com/repos/" + RepoOwner + "/" + RepoName + "/releases/latest"
	checkHeaderTimeout    = 8 * time.Second
	downloadHeaderTimeout = 12 * time.Second
	progressInterval      = 80 * time.Millisecond
)

var (
	proxyMetadataTimeout = 12 * time.Second
	proxyHeaderTimeout   = 12 * time.Second
	downloadStallTimeout = 20 * time.Second
)

// ReleaseInfo describes a GitHub release and its selected downloadable asset.
type ReleaseInfo struct {
	TagName   string
	Name      string
	Body      string
	HTMLURL   string
	AssetName string
	AssetURL  string
	AssetSize int64
	ViaProxy  string
}

// DownloadProgress reports streaming download progress.
type DownloadProgress struct {
	Downloaded int64
	Total      int64
	Percent    float32
	ViaProxy   string
}

var readWindowsProxyFunc = readWindowsProxyFromRegistry

// DetectProxyURL resolves the active proxy URL from the Windows Registry first,
// then falls back to extraEnvProxy and standard proxy environment variables.
func DetectProxyURL(extraEnvProxy string) string {
	if p := readWindowsProxyFunc(); p != "" {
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

func readWindowsProxyFromRegistry() string {
	key, err := registry.OpenKey(
		registry.CURRENT_USER,
		`Software\Microsoft\Windows\CurrentVersion\Internet Settings`,
		registry.QUERY_VALUE,
	)
	if err != nil {
		return ""
	}
	defer key.Close()

	enabled, _, err := key.GetIntegerValue("ProxyEnable")
	if err != nil || enabled != 1 {
		return ""
	}
	server, _, err := key.GetStringValue("ProxyServer")
	if err != nil {
		return ""
	}
	return parseProxyServer(server)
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
	TagName string        `json:"tag_name"`
	Name    string        `json:"name"`
	Body    string        `json:"body"`
	HTMLURL string        `json:"html_url"`
	Assets  []githubAsset `json:"assets"`
}

type githubAsset struct {
	Name               string `json:"name"`
	BrowserDownloadURL string `json:"browser_download_url"`
	Size               int64  `json:"size"`
}

// CheckLatest checks GitHub for the latest release, trying any detected proxy first
// and automatically falling back to a direct connection if the proxy attempt fails.
func CheckLatest(ctx context.Context, currentVersion string, isPortable bool, fallbackProxy string) (*ReleaseInfo, bool, error) {
	return checkLatestFromURL(ctx, latestReleaseAPIURL, currentVersion, isPortable, fallbackProxy)
}

func checkLatestFromURL(ctx context.Context, apiURL, currentVersion string, isPortable bool, fallbackProxy string) (*ReleaseInfo, bool, error) {
	var rel githubRelease
	var usedVia string

	err := doWithProxyFallback(ctx, DetectProxyURL(fallbackProxy), checkHeaderTimeout, func(attemptCtx context.Context, client *http.Client, via string, isProxy bool) error {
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
	info := &ReleaseInfo{
		TagName:   rel.TagName,
		Name:      rel.Name,
		Body:      rel.Body,
		HTMLURL:   rel.HTMLURL,
		AssetName: asset.Name,
		AssetURL:  asset.BrowserDownloadURL,
		AssetSize: asset.Size,
		ViaProxy:  usedVia,
	}
	if info.HTMLURL == "" {
		info.HTMLURL = ReleasesPageURL
	}
	hasUpdate := CompareVersions(info.TagName, currentVersion) > 0
	return info, hasUpdate, nil
}

func selectReleaseAsset(assets []githubAsset, isPortable bool) githubAsset {
	if isPortable {
		for _, a := range assets {
			lower := strings.ToLower(a.Name)
			if strings.Contains(lower, "portable") && strings.HasSuffix(lower, ".zip") {
				return a
			}
		}
		for _, a := range assets {
			if strings.HasSuffix(strings.ToLower(a.Name), ".zip") {
				return a
			}
		}
		return githubAsset{}
	}

	for _, a := range assets {
		lower := strings.ToLower(a.Name)
		if strings.Contains(lower, "setup") && strings.HasSuffix(lower, ".exe") {
			return a
		}
	}
	for _, a := range assets {
		if strings.HasSuffix(strings.ToLower(a.Name), ".exe") {
			return a
		}
	}
	return githubAsset{}
}

// DownloadAsset downloads the release asset into %TEMP%\musicfox-update\<safeName>,
// trying any detected proxy first and falling back to a direct connection with a clean .part file.
func DownloadAsset(ctx context.Context, info ReleaseInfo, fallbackProxy string, onProgress func(DownloadProgress)) (string, error) {
	if strings.TrimSpace(info.AssetURL) == "" {
		return "", errors.New("release asset URL is empty")
	}
	safeName, err := sanitizeAssetFileName(info.AssetName, info.AssetURL)
	if err != nil {
		return "", err
	}

	updateDir := filepath.Join(os.TempDir(), "musicfox-update")
	if err := os.MkdirAll(updateDir, 0o755); err != nil {
		return "", fmt.Errorf("create update directory: %w", err)
	}
	finalPath := filepath.Join(updateDir, safeName)
	partPath := finalPath + ".part"

	err = doWithProxyFallback(ctx, DetectProxyURL(fallbackProxy), downloadHeaderTimeout, func(attemptCtx context.Context, client *http.Client, via string, isProxy bool) error {
		return downloadAttempt(attemptCtx, client, via, isProxy, info, safeName, partPath, finalPath, onProgress)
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
	mu        sync.Mutex
	timer     *time.Timer
	closed    bool
	stalled   atomic.Bool
	closeOnce sync.Once
}

func newIdleTimeoutReader(rc io.ReadCloser, timeout time.Duration, onStall func()) *idleTimeoutReader {
	r := &idleTimeoutReader{
		rc:      rc,
		timeout: timeout,
		onStall: onStall,
	}
	if timeout > 0 {
		r.timer = time.AfterFunc(timeout, func() {
			r.mu.Lock()
			alreadyClosed := r.closed
			r.mu.Unlock()
			if alreadyClosed {
				return
			}
			r.stalled.Store(true)
			if r.onStall != nil {
				r.onStall()
			}
			r.closeOnce.Do(func() {
				_ = r.rc.Close()
			})
		})
	}
	return r
}

func (r *idleTimeoutReader) Read(p []byte) (int, error) {
	if r.stalled.Load() {
		return 0, errors.New("download stalled: read idle timeout")
	}
	n, err := r.rc.Read(p)
	if r.stalled.Load() {
		return n, errors.New("download stalled: read idle timeout")
	}
	if n > 0 && r.timer != nil {
		r.mu.Lock()
		if !r.closed {
			r.timer.Reset(r.timeout)
		}
		r.mu.Unlock()
	}
	return n, err
}

func (r *idleTimeoutReader) Close() error {
	r.mu.Lock()
	r.closed = true
	if r.timer != nil {
		r.timer.Stop()
	}
	r.mu.Unlock()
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
			if _, wErr := f.Write(buf[:n]); wErr != nil {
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

	var header [4]byte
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
	case strings.HasSuffix(lower, ".zip"):
		if n < 4 || header[0] != 'P' || header[1] != 'K' || header[2] != 0x03 || header[3] != 0x04 {
			return errors.New("invalid zip magic header (expected PK\\x03\\x04)")
		}
	}
	return nil
}

func doWithProxyFallback(
	ctx context.Context,
	proxyRaw string,
	headerTimeout time.Duration,
	fn func(attemptCtx context.Context, client *http.Client, via string, isProxy bool) error,
) error {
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
				Transport: proxyTransport,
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
		Transport: directTransport,
	}
	if err := fn(ctx, directClient, "直连", false); err != nil {
		if proxyErr != nil {
			return fmt.Errorf("proxy failed (%v); direct failed: %w", proxyErr, err)
		}
		return err
	}
	return nil
}

func needsElevationForDir(dir string) bool {
	f, err := os.CreateTemp(dir, ".musicfox-write-probe-*")
	if err != nil {
		var errno syscall.Errno
		if errors.As(err, &errno) && errno == windows.ERROR_ACCESS_DENIED {
			return true
		}
		return os.IsPermission(err)
	}
	name := f.Name()
	_ = f.Close()
	_ = os.Remove(name)
	return false
}

func buildSetupApplyArgs(exeDir string) string {
	return "/S --launch " + syscall.EscapeArg("--dir="+exeDir)
}

func withEnvVars(base []string, overrides map[string]string) []string {
	if len(overrides) == 0 {
		return base
	}
	upperKeys := make(map[string]struct{}, len(overrides))
	for k := range overrides {
		upperKeys[strings.ToUpper(k)] = struct{}{}
	}
	out := make([]string, 0, len(base)+len(overrides))
	for _, kv := range base {
		k, _, ok := strings.Cut(kv, "=")
		if ok {
			if _, drop := upperKeys[strings.ToUpper(k)]; drop {
				continue
			}
		}
		out = append(out, kv)
	}
	for k, v := range overrides {
		out = append(out, k+"="+v)
	}
	return out
}

func isElevationRequiredErr(err error) bool {
	var errno syscall.Errno
	return errors.As(err, &errno) && errno == windows.ERROR_ELEVATION_REQUIRED
}

func launchSetupReal(absAsset, exeDir string, elevate bool) error {
	if !elevate {
		cmd := exec.Command(absAsset, "/S", "--launch", "--dir="+exeDir)
		cmd.Dir = filepath.Dir(absAsset)
		cmd.SysProcAttr = &syscall.SysProcAttr{
			CreationFlags: windows.CREATE_NEW_PROCESS_GROUP | windows.DETACHED_PROCESS,
		}
		err := cmd.Start()
		if err == nil {
			if cmd.Process != nil {
				_ = cmd.Process.Release()
			}
			return nil
		}
		if !isElevationRequiredErr(err) {
			return fmt.Errorf("launch installer: %w", err)
		}
	}

	verb, err := windows.UTF16PtrFromString("runas")
	if err != nil {
		return err
	}
	file, err := windows.UTF16PtrFromString(absAsset)
	if err != nil {
		return err
	}
	args, err := windows.UTF16PtrFromString(buildSetupApplyArgs(exeDir))
	if err != nil {
		return err
	}
	dir, err := windows.UTF16PtrFromString(filepath.Dir(absAsset))
	if err != nil {
		return err
	}
	if err := windows.ShellExecute(0, verb, file, args, dir, windows.SW_SHOWNORMAL); err != nil {
		return fmt.Errorf("launch installer: %w", err)
	}
	return nil
}

func launchPortableReal(scriptPath, stagedDir, exeDir string) error {
	cmd := exec.Command("cmd.exe", "/D", "/C", scriptPath)
	cmd.Env = withEnvVars(os.Environ(), map[string]string{
		"MF_STAGE": stagedDir,
		"MF_DEST":  exeDir,
	})
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: windows.CREATE_NEW_PROCESS_GROUP | windows.DETACHED_PROCESS,
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start portable updater: %w", err)
	}
	if cmd.Process != nil {
		_ = cmd.Process.Release()
	}
	return nil
}

// ApplyUpdate launches the downloaded installer or extracts and applies a portable zip
// FIRST, then invokes beforeExit and terminates the process with exit code 0.
func ApplyUpdate(assetPath string, isPortable bool, exeDir string, beforeExit func()) error {
	return applyUpdateWithLauncher(assetPath, isPortable, exeDir, beforeExit, launchSetupReal, launchPortableReal, os.Exit)
}

func applyUpdateWithLauncher(
	assetPath string,
	isPortable bool,
	exeDir string,
	beforeExit func(),
	launchSetup func(absAsset, exeDir string, elevate bool) error,
	launchPortable func(scriptPath, stagedDir, exeDir string) error,
	exitFn func(int),
) error {
	if strings.TrimSpace(exeDir) == "" {
		exePath, err := os.Executable()
		if err != nil {
			return fmt.Errorf("resolve executable path: %w", err)
		}
		exeDir = filepath.Dir(exePath)
	}
	exeDir = filepath.Clean(exeDir)
	if absDir, err := filepath.Abs(exeDir); err == nil {
		exeDir = absDir
	}

	if !isPortable {
		absAsset, err := filepath.Abs(filepath.Clean(strings.TrimSpace(assetPath)))
		if err != nil {
			return fmt.Errorf("resolve installer path: %w", err)
		}
		if info, err := os.Stat(absAsset); err != nil || info.IsDir() {
			if err != nil {
				return fmt.Errorf("installer not accessible: %w", err)
			}
			return errors.New("installer path is a directory")
		}

		elevate := needsElevationForDir(exeDir)
		if err := launchSetup(absAsset, exeDir, elevate); err != nil {
			return err
		}
		if beforeExit != nil {
			beforeExit()
		}
		if exitFn != nil {
			exitFn(0)
		}
		return nil
	}

	updateDir := filepath.Join(os.TempDir(), "musicfox-update")
	stagedDir := filepath.Clean(filepath.Join(updateDir, "staged"))
	if absStage, err := filepath.Abs(stagedDir); err == nil {
		stagedDir = absStage
	}
	if err := extractPortableZip(assetPath, stagedDir); err != nil {
		return err
	}

	scriptPath := filepath.Join(updateDir, "apply.cmd")
	scriptContent := buildPortableApplyScript()
	if err := os.WriteFile(scriptPath, []byte(scriptContent), 0o644); err != nil {
		return fmt.Errorf("write apply script: %w", err)
	}

	if err := launchPortable(scriptPath, stagedDir, exeDir); err != nil {
		return err
	}
	if beforeExit != nil {
		beforeExit()
	}
	if exitFn != nil {
		exitFn(0)
	}
	return nil
}

func extractPortableZip(zipPath, stagedDir string) error {
	if err := os.RemoveAll(stagedDir); err != nil {
		return fmt.Errorf("clean staged dir: %w", err)
	}
	if err := os.MkdirAll(stagedDir, 0o755); err != nil {
		return fmt.Errorf("create staged dir: %w", err)
	}

	r, err := zip.OpenReader(zipPath)
	if err != nil {
		return fmt.Errorf("open zip archive: %w", err)
	}
	defer r.Close()

	cleanBase := filepath.Clean(stagedDir)
	for _, f := range r.File {
		relName := strings.ReplaceAll(f.Name, "\\", "/")
		if strings.HasPrefix(relName, "/") || strings.Contains(relName, ":") {
			return fmt.Errorf("unsafe zip entry path: %q", f.Name)
		}
		target := filepath.Join(cleanBase, filepath.FromSlash(relName))
		rel, err := filepath.Rel(cleanBase, target)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
			return fmt.Errorf("zip-slip path rejected: %q", f.Name)
		}
		if isProtectedPortablePath(rel) {
			continue
		}
		if f.Mode()&os.ModeSymlink != 0 {
			continue
		}
		if f.FileInfo().IsDir() {
			if err := os.MkdirAll(target, 0o755); err != nil {
				return fmt.Errorf("create zip dir: %w", err)
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return fmt.Errorf("create zip parent dir: %w", err)
		}
		if err := copyZipEntry(f, target); err != nil {
			return err
		}
	}

	exePath := filepath.Join(cleanBase, "MusicFox.exe")
	info, err := os.Stat(exePath)
	if err != nil || info.IsDir() {
		return errors.New("staged portable package missing MusicFox.exe")
	}
	return nil
}

func copyZipEntry(f *zip.File, target string) error {
	rc, err := f.Open()
	if err != nil {
		return fmt.Errorf("open zip entry %q: %w", f.Name, err)
	}
	defer rc.Close()

	out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return fmt.Errorf("create extracted file %q: %w", target, err)
	}
	if _, err := io.Copy(out, rc); err != nil {
		_ = out.Close()
		return fmt.Errorf("extract zip entry %q: %w", f.Name, err)
	}
	if err := out.Close(); err != nil {
		return fmt.Errorf("close extracted file %q: %w", target, err)
	}
	return nil
}

func isProtectedPortablePath(rel string) bool {
	if rel == "." || rel == "" {
		return false
	}
	first := strings.SplitN(rel, string(filepath.Separator), 2)[0]
	switch strings.ToLower(first) {
	case "portable.mode", "data", "cache":
		return true
	default:
		return false
	}
}

func buildPortableApplyScript() string {
	var b strings.Builder
	b.WriteString("@echo off\r\n")
	b.WriteString("chcp 65001 > nul\r\n")
	b.WriteString("ping 127.0.0.1 -n 3 > nul\r\n")
	b.WriteString("robocopy \"%MF_STAGE%\\.\" \"%MF_DEST%\\.\" /E /IS /IT /R:5 /W:1 /XF portable.mode /XD data cache > nul\r\n")
	b.WriteString("start \"\" /D \"%MF_DEST%\\.\" \"%MF_DEST%\\MusicFox.exe\"\r\n")
	b.WriteString("rmdir /S /Q \"%MF_STAGE%\\.\" > nul 2>&1\r\n")
	b.WriteString("(goto) 2>nul & del \"%~f0\"\r\n")
	return b.String()
}
