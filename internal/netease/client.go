package netease

import (
	"bytes"
	"compress/zlib"
	"context"
	"crypto/md5"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"math/rand/v2"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/buger/jsonparser"
	"github.com/go-musicfox/netease-music/util"
	qrcode "github.com/skip2/go-qrcode"

	"github.com/Scluzlep/musicfox-gui/internal/config"
	"github.com/Scluzlep/musicfox-gui/internal/lyric"
	"github.com/Scluzlep/musicfox-gui/internal/protocol"
)

const (
	songDetailChunkSize = 400
	pendingLikeTTL      = 12 * time.Second
	defaultBrowserUA    = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/124.0.0.0 Safari/537.36"
)

var (
	useSystemProxy    atomic.Bool
	neteaseTransport  = newNeteaseTransport()
	neteaseHTTPClient = &http.Client{
		Timeout:   15 * time.Second,
		Transport: neteaseTransport,
	}
	globalJarMu sync.Mutex

	allQualityTiers = []string{
		"jymaster",
		"sky",
		"jyeffect",
		"hires",
		"lossless",
		"exhigh",
		"higher",
		"standard",
	}
)

func newNeteaseTransport() *http.Transport {
	var tr *http.Transport
	if base, ok := http.DefaultTransport.(*http.Transport); ok && base != nil {
		tr = base.Clone()
	} else {
		tr = &http.Transport{}
	}
	tr.Proxy = func(r *http.Request) (*url.URL, error) {
		if useSystemProxy.Load() {
			return config.SystemProxyForRequest(r)
		}
		return nil, nil
	}
	return tr
}

// InitialProxyURL returns the first valid proxy URL captured at process startup.
func InitialProxyURL() string {
	return config.InitialProxyURL()
}

// ApplyProxyMode toggles whether neteaseTransport routes requests through the system proxy.
func ApplyProxyMode(mode string) {
	useSystemProxy.Store(strings.EqualFold(strings.TrimSpace(mode), "system"))
	neteaseTransport.CloseIdleConnections()
}

type pendingLike struct {
	liked bool
	until time.Time
}

type Client struct {
	jar        *config.PersistentCookieJar
	httpClient *http.Client

	likeMu       sync.RWMutex
	likedID      map[int64]bool
	authEpoch    uint64
	pendingLikes map[int64]pendingLike

	cloudMu     sync.RWMutex
	cloudSyncMu sync.Mutex
	cloudCache  *cloudDiskIndex
}

func NewClient(jar *config.PersistentCookieJar) *Client {
	if jar != nil {
		globalJarMu.Lock()
		util.SetGlobalCookieJar(jar)
		globalJarMu.Unlock()
	}
	return &Client{
		jar:          jar,
		httpClient:   neteaseHTTPClient,
		likedID:      make(map[int64]bool),
		pendingLikes: make(map[int64]pendingLike),
	}
}

func getGlobalCookieJar() http.CookieJar {
	globalJarMu.Lock()
	defer globalJarMu.Unlock()
	return util.GetGlobalCookieJar()
}

func (c *Client) cookieJar() http.CookieJar {
	if c != nil && c.jar != nil {
		return c.jar
	}
	return getGlobalCookieJar()
}

func (c *Client) SetHTTPClient(hc *http.Client) {
	if c != nil && hc != nil {
		c.httpClient = hc
	}
}

func (c *Client) httpClientOrDefault() *http.Client {
	if c != nil && c.httpClient != nil {
		return c.httpClient
	}
	return neteaseHTTPClient
}

func (c *Client) callWeapi(apiURL string, data map[string]any, cookies ...*http.Cookie) (int, []byte, error) {
	return c.callWeapiCtx(context.Background(), apiURL, data, cookies...)
}

func (c *Client) callWeapiCtx(ctx context.Context, apiURL string, data map[string]any, cookies ...*http.Cookie) (int, []byte, error) {
	return callWeapiJSONWithClientCtx(ctx, c.httpClientOrDefault(), c.cookieJar(), apiURL, data, cookies)
}

func (c *Client) callEapiCtx(ctx context.Context, eapiPath, apiURL string, data map[string]any, cookies ...*http.Cookie) (int, []byte, error) {
	return callEapiJSONWithClientCtx(ctx, c.httpClientOrDefault(), c.cookieJar(), eapiPath, apiURL, data, cookies)
}

func callWeapiJSON(apiURL string, data map[string]any) (int, []byte, error) {
	return callWeapiJSONWithJarCtx(context.Background(), getGlobalCookieJar(), apiURL, data, nil)
}

func callWeapiJSONWithJar(jar http.CookieJar, apiURL string, data map[string]any, cookies []*http.Cookie) (int, []byte, error) {
	return callWeapiJSONWithJarCtx(context.Background(), jar, apiURL, data, cookies)
}

func callWeapiJSONWithJarCtx(ctx context.Context, jar http.CookieJar, apiURL string, data map[string]any, cookies []*http.Cookie) (int, []byte, error) {
	return callWeapiJSONWithClientCtx(ctx, neteaseHTTPClient, jar, apiURL, data, cookies)
}

func padEncSecKey(encoded map[string]string) {
	if k := encoded["encSecKey"]; len(k) > 0 && len(k) < 256 {
		encoded["encSecKey"] = strings.Repeat("0", 256-len(k)) + k
	}
}

func addMergedCookies(req *http.Request, jar http.CookieJar, cookies []*http.Cookie) {
	if req == nil || req.URL == nil {
		return
	}
	var overrides map[string]*http.Cookie
	var overrideOrder []string
	for _, ck := range cookies {
		if ck == nil || ck.Name == "" {
			continue
		}
		if overrides == nil {
			overrides = make(map[string]*http.Cookie, len(cookies))
		}
		if _, exists := overrides[ck.Name]; !exists {
			overrideOrder = append(overrideOrder, ck.Name)
		}
		overrides[ck.Name] = ck
	}
	if jar != nil {
		for _, ck := range jar.Cookies(req.URL) {
			if ck == nil || ck.Name == "" {
				continue
			}
			if _, overridden := overrides[ck.Name]; overridden {
				continue
			}
			req.AddCookie(ck)
		}
	}
	for _, name := range overrideOrder {
		req.AddCookie(overrides[name])
	}
}

func callWeapiJSONWithClientCtx(ctx context.Context, httpClient *http.Client, jar http.CookieJar, apiURL string, data map[string]any, cookies []*http.Cookie) (int, []byte, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if httpClient == nil {
		httpClient = neteaseHTTPClient
	}
	payload := make(map[string]any, len(data)+1)
	for k, v := range data {
		payload[k] = v
	}
	if _, ok := payload["csrf_token"]; !ok {
		payload["csrf_token"] = util.GetCsrfToken(jar)
	}

	encoded, err := util.ApiParamsEncode(payload)
	if err != nil {
		return 0, nil, fmt.Errorf("encode weapi params: %w", err)
	}
	padEncSecKey(encoded)

	form := url.Values{}
	for k, v := range encoded {
		form.Set(k, v)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, apiURL, strings.NewReader(form.Encode()))
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Referer", "https://music.163.com")
	req.Header.Set("Origin", "https://music.163.com")
	req.Header.Set("User-Agent", defaultBrowserUA)
	addMergedCookies(req, jar, cookies)

	resp, err := httpClient.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()

	if jar != nil {
		if rc := resp.Cookies(); len(rc) > 0 {
			targetURL := req.URL
			if resp.Request != nil && resp.Request.URL != nil {
				targetURL = resp.Request.URL
			}
			jar.SetCookies(targetURL, rc)
		}
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, 32*1024*1024))
	if err != nil {
		return resp.StatusCode, nil, err
	}

	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return resp.StatusCode, body, fmt.Errorf("netease returned non-JSON response (http %d): %s", resp.StatusCode, previewNonJSON(trimmed))
	}

	var env struct {
		Code *int `json:"code"`
	}
	if err := json.Unmarshal(trimmed, &env); err != nil {
		return resp.StatusCode, trimmed, fmt.Errorf("netease invalid JSON (http %d): %w", resp.StatusCode, err)
	}
	code := resp.StatusCode
	if env.Code != nil {
		code = *env.Code
	}
	return code, trimmed, nil
}

func decodeMaybeZlib(body []byte) []byte {
	if len(body) >= 2 && body[0] == 0x78 {
		if r, err := zlib.NewReader(bytes.NewReader(body)); err == nil {
			var out bytes.Buffer
			if _, err := io.Copy(&out, io.LimitReader(r, 32*1024*1024)); err == nil && out.Len() > 0 {
				_ = r.Close()
				return out.Bytes()
			}
			_ = r.Close()
		}
	}
	return body
}

func cookieValueFromJar(jar http.CookieJar, targetURL *url.URL, name string) string {
	if jar == nil || targetURL == nil {
		return ""
	}
	for _, ck := range jar.Cookies(targetURL) {
		if ck != nil && ck.Name == name && ck.Value != "" {
			return ck.Value
		}
	}
	return ""
}

func callEapiJSONWithClientCtx(ctx context.Context, httpClient *http.Client, jar http.CookieJar, eapiPath, apiURL string, data map[string]any, cookies []*http.Cookie) (int, []byte, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if httpClient == nil {
		httpClient = neteaseHTTPClient
	}
	musicURL, _ := url.Parse("https://music.163.com")
	csrfToken := util.GetCsrfToken(jar)
	deviceID := cookieValueFromJar(jar, musicURL, "deviceId")
	if deviceID == "" {
		deviceID = util.CheckSDeviceId(jar)
	}
	if deviceID == "" {
		deviceID = "0000000000000000000000000000000000000000000000000000"
	}
	now := time.Now()
	header := map[string]string{
		"osver":       "",
		"deviceId":    deviceID,
		"appver":      "8.10.90",
		"versioncode": "140",
		"mobilename":  "",
		"buildver":    strconv.FormatInt(now.Unix(), 10),
		"resolution":  "1920x1080",
		"__csrf":      csrfToken,
		"os":          "pc",
		"channel":     "",
		"requestId":   fmt.Sprintf("%d%03d", now.UnixMilli(), rand.IntN(1000)),
	}
	if musicU := cookieValueFromJar(jar, musicURL, "MUSIC_U"); musicU != "" {
		header["MUSIC_U"] = musicU
	}
	if musicA := cookieValueFromJar(jar, musicURL, "MUSIC_A"); musicA != "" {
		header["MUSIC_A"] = musicA
	}

	eapiData := make(map[string]any, len(data)+1)
	for k, v := range data {
		eapiData[k] = v
	}
	eapiData["header"] = header

	encoded := util.Eapi(eapiPath, eapiData)
	form := url.Values{}
	for k, v := range encoded {
		form.Set(k, v)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, apiURL, strings.NewReader(form.Encode()))
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Referer", "https://music.163.com")
	req.Header.Set("Origin", "https://music.163.com")
	req.Header.Set("User-Agent", defaultBrowserUA)

	mergedCookies := make([]*http.Cookie, 0, len(cookies)+2)
	mergedCookies = append(mergedCookies,
		&http.Cookie{Name: "os", Value: "pc"},
		&http.Cookie{Name: "appver", Value: "8.10.90"},
	)
	mergedCookies = append(mergedCookies, cookies...)
	addMergedCookies(req, jar, mergedCookies)

	resp, err := httpClient.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()

	if jar != nil {
		if rc := resp.Cookies(); len(rc) > 0 {
			targetURL := req.URL
			if resp.Request != nil && resp.Request.URL != nil {
				targetURL = resp.Request.URL
			}
			jar.SetCookies(targetURL, rc)
		}
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, 32*1024*1024))
	if err != nil {
		return resp.StatusCode, nil, err
	}
	body = decodeMaybeZlib(body)

	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return resp.StatusCode, body, fmt.Errorf("netease returned non-JSON response (http %d): %s", resp.StatusCode, previewNonJSON(trimmed))
	}

	var env struct {
		Code *int `json:"code"`
	}
	if err := json.Unmarshal(trimmed, &env); err != nil {
		return resp.StatusCode, trimmed, fmt.Errorf("netease invalid JSON (http %d): %w", resp.StatusCode, err)
	}
	code := resp.StatusCode
	if env.Code != nil {
		code = *env.Code
	}
	return code, trimmed, nil
}

func previewNonJSON(trimmed []byte) string {
	if len(trimmed) == 0 {
		return "empty body"
	}
	s := strings.Join(strings.Fields(string(trimmed)), " ")
	const maxRunes = 120
	if utf8.RuneCountInString(s) > maxRunes {
		return string([]rune(s)[:maxRunes]) + "..."
	}
	return s
}

func apiError(op string, code int, body []byte) error {
	if msg, err := jsonparser.GetString(body, "message"); err == nil && msg != "" {
		return fmt.Errorf("%s (%d): %s", op, code, msg)
	}
	if msg, err := jsonparser.GetString(body, "msg"); err == nil && msg != "" {
		return fmt.Errorf("%s (%d): %s", op, code, msg)
	}
	return fmt.Errorf("%s (code=%d)", op, code)
}

func (c *Client) HasLoginCookie() bool {
	return c.jar != nil && c.jar.HasMusicU()
}

func (c *Client) Logout() {
	_, _, _ = c.callWeapi("https://music.163.com/weapi/logout", map[string]any{})
	if c.jar != nil {
		c.jar.Clear()
	}
	c.likeMu.Lock()
	c.authEpoch++
	c.likedID = make(map[int64]bool)
	c.pendingLikes = make(map[int64]pendingLike)
	c.likeMu.Unlock()
	c.invalidateCloudCache()
}

func (c *Client) StartQRLogin() (protocol.QRStartResponse, error) {
	code, body, err := c.callWeapi("https://music.163.com/weapi/login/qrcode/unikey", map[string]any{
		"type":         1,
		"noCheckToken": true,
	})
	if err != nil {
		return protocol.QRStartResponse{}, err
	}
	if code != 200 {
		return protocol.QRStartResponse{}, apiError("failed to get QR key", code, body)
	}
	var payload struct {
		UniKey string `json:"unikey"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return protocol.QRStartResponse{}, err
	}
	if payload.UniKey == "" {
		return protocol.QRStartResponse{}, fmt.Errorf("empty QR unikey")
	}
	chainID := util.GenerateChainID(c.cookieJar())
	qrURL := "http://music.163.com/login?codekey=" + payload.UniKey + "&chainId=" + chainID
	pngBytes, err := qrcode.Encode(qrURL, qrcode.Medium, 256)
	if err != nil {
		return protocol.QRStartResponse{}, err
	}
	return protocol.QRStartResponse{
		UniKey:      payload.UniKey,
		QRCodeURL:   qrURL,
		QRPNGBase64: base64.StdEncoding.EncodeToString(pngBytes),
	}, nil
}

func (c *Client) CheckQRLogin(unikey string) (protocol.QRCheckResponse, error) {
	if unikey == "" {
		return protocol.QRCheckResponse{}, fmt.Errorf("empty unikey")
	}
	code, body, err := c.callWeapi("https://music.163.com/weapi/login/qrcode/client/login", map[string]any{
		"type":         1,
		"noCheckToken": true,
		"key":          unikey,
	}, &http.Cookie{Name: "os", Value: "pc"})
	if err != nil {
		return protocol.QRCheckResponse{}, err
	}
	msg, _ := jsonparser.GetString(body, "message")
	res := protocol.QRCheckResponse{
		Code:    code,
		Message: msg,
	}
	if code == 803 {
		if c.jar != nil {
			c.jar.SaveNow()
		}
		c.likeMu.Lock()
		c.authEpoch++
		c.likeMu.Unlock()
		c.invalidateCloudCache()
		var accErr error
		for attempt := 0; attempt < 3; attempt++ {
			prof, err := c.AccountInfo()
			if err == nil && prof != nil {
				res.Profile = prof
				accErr = nil
				break
			}
			accErr = err
			if attempt < 2 {
				time.Sleep(250 * time.Millisecond)
			}
		}
		if res.Profile == nil && accErr != nil {
			res.Message = accErr.Error()
		}
	}
	return res, nil
}

func parseCountryCode(cc string) (string, error) {
	s := strings.TrimSpace(cc)
	s = strings.TrimPrefix(s, "+")
	if s == "" {
		return "86", nil
	}
	if len(s) > 5 {
		return "", fmt.Errorf("区号格式有误，请输入有效国家/地区区号")
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return "", fmt.Errorf("区号格式有误，请输入纯数字区号")
		}
	}
	return s, nil
}

func normalizePhoneInput(raw string) (string, error) {
	var b strings.Builder
	for _, r := range strings.TrimSpace(raw) {
		switch {
		case r >= '0' && r <= '9':
			b.WriteRune(r)
		case r == ' ' || r == '-' || r == '\t':
			continue
		default:
			return "", fmt.Errorf("请输入有效的手机号码")
		}
	}
	phone := b.String()
	if len(phone) < 5 || len(phone) > 20 {
		return "", fmt.Errorf("请输入有效的手机号码")
	}
	return phone, nil
}

func normalizeEmailInput(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	at := strings.IndexByte(s, '@')
	if at <= 0 || at >= len(s)-1 || strings.ContainsAny(s, " \t\r\n") {
		return "", fmt.Errorf("请输入有效的网易云邮箱账号")
	}
	domain := s[at+1:]
	if !strings.Contains(domain, ".") || strings.HasPrefix(domain, ".") || strings.HasSuffix(domain, ".") {
		return "", fmt.Errorf("请输入有效的网易云邮箱账号")
	}
	return s, nil
}

func normalizeCaptchaInput(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if len(s) < 4 || len(s) > 8 {
		return "", fmt.Errorf("请输入完整的短信验证码")
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return "", fmt.Errorf("短信验证码应为纯数字")
		}
	}
	return s, nil
}

func extractAPIMessage(body []byte) string {
	if msg, err := jsonparser.GetString(body, "message"); err == nil && strings.TrimSpace(msg) != "" {
		return strings.TrimSpace(msg)
	}
	if msg, err := jsonparser.GetString(body, "msg"); err == nil && strings.TrimSpace(msg) != "" {
		return strings.TrimSpace(msg)
	}
	return ""
}

func humanizeLoginError(op string, code int, body []byte) error {
	msg := extractAPIMessage(body)
	switch code {
	case 501:
		return fmt.Errorf("%s: 账号不存在，请检查输入", op)
	case 502:
		if msg != "" {
			return fmt.Errorf("%s: %s", op, msg)
		}
		return fmt.Errorf("%s: 账号或密码错误", op)
	case 503:
		if msg != "" {
			return fmt.Errorf("%s: %s", op, msg)
		}
		return fmt.Errorf("%s: 验证码错误或已过期", op)
	case 400:
		if msg != "" {
			return fmt.Errorf("%s: %s", op, msg)
		}
		return fmt.Errorf("%s: 请求参数有误，请检查手机号或区号", op)
	case 405, -460, -462, 8821, 250:
		if msg != "" {
			return fmt.Errorf("%s (%d): %s（触发安全验证，建议切换扫码登录）", op, code, msg)
		}
		return fmt.Errorf("%s (%d): 当前网络或账号触发安全验证，建议切换扫码登录或稍后再试", op, code)
	default:
		return apiError(op, code, body)
	}
}

func importCookieStringIntoJar(jar http.CookieJar, raw string) {
	if jar == nil || strings.TrimSpace(raw) == "" {
		return
	}
	parts := strings.Split(raw, ";")
	var cookies []*http.Cookie
	seen := make(map[string]int)
	for _, seg := range parts {
		seg = strings.TrimSpace(seg)
		if seg == "" {
			continue
		}
		eq := strings.IndexByte(seg, '=')
		if eq <= 0 {
			continue
		}
		name := strings.TrimSpace(seg[:eq])
		val := strings.TrimSpace(seg[eq+1:])
		switch strings.ToLower(name) {
		case "path", "domain", "expires", "max-age", "httponly", "secure", "samesite", "priority":
			continue
		}
		if val == "" {
			continue
		}
		ck := &http.Cookie{
			Name:  name,
			Value: val,
			Path:  "/",
		}
		if idx, ok := seen[name]; ok {
			cookies[idx] = ck
		} else {
			seen[name] = len(cookies)
			cookies = append(cookies, ck)
		}
	}
	if len(cookies) == 0 {
		return
	}
	for _, rawURL := range []string{"https://music.163.com", "https://interface.music.163.com"} {
		if u, err := url.Parse(rawURL); err == nil {
			jar.SetCookies(u, cookies)
		}
	}
}

func parseProfileFromLoginBody(body []byte) *protocol.UserProfile {
	var payload struct {
		Profile *struct {
			UserID    int64  `json:"userId"`
			Nickname  string `json:"nickname"`
			AvatarURL string `json:"avatarUrl"`
		} `json:"profile"`
		Account *struct {
			ID       int64  `json:"id"`
			UserName string `json:"userName"`
		} `json:"account"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil
	}
	if payload.Profile != nil && payload.Profile.UserID != 0 {
		return &protocol.UserProfile{
			UserID:    payload.Profile.UserID,
			Nickname:  payload.Profile.Nickname,
			AvatarURL: normalizeHTTPS(payload.Profile.AvatarURL),
		}
	}
	if payload.Account != nil && payload.Account.ID != 0 {
		return &protocol.UserProfile{
			UserID:   payload.Account.ID,
			Nickname: payload.Account.UserName,
		}
	}
	return nil
}

func (c *Client) completeDirectLogin(ctx context.Context, op string, code int, body []byte) (*protocol.UserProfile, error) {
	if code != 200 {
		return nil, humanizeLoginError(op, code, body)
	}
	if rawCookie, err := jsonparser.GetString(body, "cookie"); err == nil && strings.TrimSpace(rawCookie) != "" {
		if !c.HasLoginCookie() || strings.Contains(rawCookie, "MUSIC_U=") {
			importCookieStringIntoJar(c.cookieJar(), rawCookie)
		}
	}
	if c.jar != nil {
		c.jar.SaveNow()
	}
	c.likeMu.Lock()
	c.authEpoch++
	c.likeMu.Unlock()
	c.invalidateCloudCache()

	if prof := parseProfileFromLoginBody(body); prof != nil && prof.UserID != 0 {
		return prof, nil
	}
	var accErr error
	for attempt := 0; attempt < 3; attempt++ {
		if ctx != nil && ctx.Err() != nil {
			return nil, ctx.Err()
		}
		prof, err := c.AccountInfo()
		if err == nil && prof != nil && prof.UserID != 0 {
			return prof, nil
		}
		accErr = err
		if attempt < 2 {
			time.Sleep(200 * time.Millisecond)
		}
	}
	if accErr != nil {
		return nil, fmt.Errorf("%s: 获取用户信息失败: %w", op, accErr)
	}
	return nil, fmt.Errorf("%s: 登录态未生效，请改用扫码登录", op)
}

// SendCaptcha requests a NetEase SMS verification code for a phone number.
func (c *Client) SendCaptcha(ctx context.Context, phone, countryCode string) error {
	cleanPhone, err := normalizePhoneInput(phone)
	if err != nil {
		return err
	}
	ctcode, err := parseCountryCode(countryCode)
	if err != nil {
		return err
	}
	code, body, err := c.callWeapiCtx(ctx, "https://music.163.com/weapi/sms/captcha/sent", map[string]any{
		"ctcode":    ctcode,
		"cellphone": cleanPhone,
		"secrete":   "music_middleuser_pclogin",
	}, &http.Cookie{Name: "os", Value: "pc"})
	if err != nil {
		return err
	}
	if code != 200 {
		return humanizeLoginError("发送验证码失败", code, body)
	}
	return nil
}

// LoginCellphoneCaptcha authenticates via phone number and SMS verification code.
func (c *Client) LoginCellphoneCaptcha(ctx context.Context, phone, countryCode, captcha string) (*protocol.UserProfile, error) {
	cleanPhone, err := normalizePhoneInput(phone)
	if err != nil {
		return nil, err
	}
	ctcode, err := parseCountryCode(countryCode)
	if err != nil {
		return nil, err
	}
	cleanCaptcha, err := normalizeCaptchaInput(captcha)
	if err != nil {
		return nil, err
	}
	code, body, err := c.callWeapiCtx(ctx, "https://music.163.com/weapi/login/cellphone", map[string]any{
		"phone":         cleanPhone,
		"countrycode":   ctcode,
		"captcha":       cleanCaptcha,
		"password":      "",
		"rememberLogin": "true",
		"type":          "1",
		"https":         "true",
		"remember":      "true",
	}, &http.Cookie{Name: "os", Value: "pc"}, &http.Cookie{Name: "__remember_me", Value: "true"})
	if err != nil {
		return nil, err
	}
	return c.completeDirectLogin(ctx, "验证码登录失败", code, body)
}

// LoginPassword authenticates via cellphone or NetEase email + password (auto-detecting '@' for email).
func (c *Client) LoginPassword(ctx context.Context, account, password, countryCode string) (*protocol.UserProfile, error) {
	trimmedAcc := strings.TrimSpace(account)
	if trimmedAcc == "" {
		return nil, fmt.Errorf("请输入手机号或邮箱")
	}
	if password == "" {
		return nil, fmt.Errorf("请输入登录密码")
	}
	sum := md5.Sum([]byte(password))
	md5Pwd := hex.EncodeToString(sum[:])

	if strings.Contains(trimmedAcc, "@") {
		email, err := normalizeEmailInput(trimmedAcc)
		if err != nil {
			return nil, err
		}
		code, body, err := c.callWeapiCtx(ctx, "https://music.163.com/weapi/login", map[string]any{
			"username":      email,
			"password":      md5Pwd,
			"rememberLogin": "true",
		}, &http.Cookie{Name: "os", Value: "ios"}, &http.Cookie{Name: "appver", Value: "8.7.01"}, &http.Cookie{Name: "__remember_me", Value: "true"})
		if err != nil {
			return nil, err
		}
		return c.completeDirectLogin(ctx, "密码登录失败", code, body)
	}

	cleanPhone, err := normalizePhoneInput(trimmedAcc)
	if err != nil {
		return nil, err
	}
	ctcode, err := parseCountryCode(countryCode)
	if err != nil {
		return nil, err
	}
	code, body, err := c.callWeapiCtx(ctx, "https://music.163.com/weapi/login/cellphone", map[string]any{
		"phone":         cleanPhone,
		"countrycode":   ctcode,
		"password":      md5Pwd,
		"rememberLogin": "true",
		"type":          "1",
		"https":         "true",
		"remember":      "true",
	}, &http.Cookie{Name: "os", Value: "pc"}, &http.Cookie{Name: "__remember_me", Value: "true"})
	if err != nil {
		return nil, err
	}
	return c.completeDirectLogin(ctx, "密码登录失败", code, body)
}

func (c *Client) AccountInfo() (*protocol.UserProfile, error) {
	code, body, err := c.callWeapi("https://music.163.com/weapi/nuser/account/get", map[string]any{})
	if err != nil {
		return nil, err
	}
	if code != 200 {
		return nil, apiError("account info failed", code, body)
	}
	var payload struct {
		Code    int `json:"code"`
		Profile *struct {
			UserID    int64  `json:"userId"`
			Nickname  string `json:"nickname"`
			AvatarURL string `json:"avatarUrl"`
		} `json:"profile"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, err
	}
	if payload.Profile == nil || payload.Profile.UserID == 0 {
		return nil, fmt.Errorf("not logged in")
	}
	return &protocol.UserProfile{
		UserID:    payload.Profile.UserID,
		Nickname:  payload.Profile.Nickname,
		AvatarURL: normalizeHTTPS(payload.Profile.AvatarURL),
	}, nil
}

func (c *Client) RefreshLikes(uid int64) error {
	if uid == 0 {
		return nil
	}
	c.likeMu.RLock()
	epoch := c.authEpoch
	c.likeMu.RUnlock()

	code, body, err := c.callWeapi("https://music.163.com/weapi/song/like/get", map[string]any{
		"uid": uid,
	})
	if err != nil {
		return err
	}
	if code != 200 {
		return apiError("likelist failed", code, body)
	}
	var payload struct {
		IDs []int64 `json:"ids"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return err
	}
	next := make(map[int64]bool, len(payload.IDs))
	for _, id := range payload.IDs {
		next[id] = true
	}

	c.likeMu.Lock()
	defer c.likeMu.Unlock()
	if c.authEpoch != epoch {
		return nil
	}
	now := time.Now()
	for id, pl := range c.pendingLikes {
		if !now.Before(pl.until) {
			delete(c.pendingLikes, id)
			continue
		}
		if pl.liked {
			next[id] = true
		} else {
			delete(next, id)
		}
	}
	c.likedID = next
	return nil
}

func (c *Client) IsLiked(id int64) bool {
	c.likeMu.RLock()
	defer c.likeMu.RUnlock()
	return c.likedID[id]
}

func (c *Client) LikedIDs() []int64 {
	c.likeMu.RLock()
	defer c.likeMu.RUnlock()
	ids := make([]int64, 0, len(c.likedID))
	for id, liked := range c.likedID {
		if liked {
			ids = append(ids, id)
		}
	}
	return ids
}

func (c *Client) SetLike(id int64, like bool) error {
	c.likeMu.RLock()
	epoch := c.authEpoch
	c.likeMu.RUnlock()

	code, body, err := c.callWeapi("https://music.163.com/weapi/radio/like", map[string]any{
		"trackId": strconv.FormatInt(id, 10),
		"alg":     "itembased",
		"time":    "3",
		"like":    strconv.FormatBool(like),
	}, &http.Cookie{Name: "os", Value: "pc"}, &http.Cookie{Name: "appver", Value: "2.7.1.198277"})
	if err != nil {
		return err
	}
	if code != 200 {
		return apiError("like failed", code, body)
	}
	c.likeMu.Lock()
	defer c.likeMu.Unlock()
	if c.authEpoch != epoch {
		return nil
	}
	if c.likedID == nil {
		c.likedID = make(map[int64]bool)
	}
	if c.pendingLikes == nil {
		c.pendingLikes = make(map[int64]pendingLike)
	}
	now := time.Now()
	for k, pl := range c.pendingLikes {
		if !now.Before(pl.until) {
			delete(c.pendingLikes, k)
		}
	}
	c.pendingLikes[id] = pendingLike{
		liked: like,
		until: now.Add(pendingLikeTTL),
	}
	if like {
		c.likedID[id] = true
	} else {
		delete(c.likedID, id)
	}
	return nil
}

func (c *Client) UserPlaylists(uid int64) ([]protocol.Playlist, error) {
	if uid == 0 {
		return nil, fmt.Errorf("not logged in")
	}
	const pageLimit = 200
	const maxItems = 2000
	var out []protocol.Playlist
	seen := make(map[int64]bool)
	for offset := 0; offset < maxItems; offset += pageLimit {
		code, body, err := c.callWeapi("https://music.163.com/weapi/user/playlist", map[string]any{
			"uid":          uid,
			"limit":        pageLimit,
			"offset":       offset,
			"includeVideo": true,
		})
		if err != nil {
			return nil, err
		}
		if code != 200 {
			return nil, apiError("user playlist failed", code, body)
		}
		var payload struct {
			More     bool          `json:"more"`
			Playlist []rawPlaylist `json:"playlist"`
		}
		if err := json.Unmarshal(body, &payload); err != nil {
			return nil, err
		}
		added := 0
		for _, p := range payload.Playlist {
			if p.ID == 0 || seen[p.ID] {
				continue
			}
			seen[p.ID] = true
			out = append(out, p.toDTO())
			added++
		}
		if !payload.More || len(payload.Playlist) == 0 || added == 0 || len(out) >= maxItems {
			break
		}
	}
	return out, nil
}

type songIDRef struct {
	ID int64 `json:"id"`
}

func buildSongDetailParams(ids []int64) (string, string) {
	refs := make([]songIDRef, len(ids))
	idStrs := make([]string, len(ids))
	for i, id := range ids {
		refs[i] = songIDRef{ID: id}
		idStrs[i] = strconv.FormatInt(id, 10)
	}
	cBytes, _ := json.Marshal(refs)
	return string(cBytes), "[" + strings.Join(idStrs, ",") + "]"
}

func (c *Client) PlaylistTracks(pid int64) ([]protocol.Track, error) {
	detail, err := c.PlaylistDetail(pid)
	if err != nil {
		return nil, err
	}
	return detail.Tracks, nil
}

func (c *Client) PlaylistDetail(pid int64) (protocol.PlaylistDetailResponse, error) {
	if pid <= 0 {
		return protocol.PlaylistDetailResponse{}, fmt.Errorf("invalid playlist id %d", pid)
	}
	code, body, err := c.callWeapi("https://music.163.com/weapi/v6/playlist/detail", map[string]any{
		"id": pid,
		"n":  100000,
		"s":  0,
	}, &http.Cookie{Name: "os", Value: "pc"})
	if err != nil {
		return protocol.PlaylistDetailResponse{}, err
	}
	if code != 200 {
		return protocol.PlaylistDetailResponse{}, apiError("playlist detail failed", code, body)
	}

	var detail struct {
		Playlist struct {
			rawPlaylist
			Tracks   []rawTrack `json:"tracks"`
			TrackIDs []struct {
				ID int64 `json:"id"`
			} `json:"trackIds"`
		} `json:"playlist"`
	}
	if err := json.Unmarshal(body, &detail); err != nil {
		return protocol.PlaylistDetailResponse{}, err
	}

	plMeta := detail.Playlist.rawPlaylist.toDTO()
	if plMeta.ID == 0 {
		plMeta.ID = pid
	}

	if len(detail.Playlist.TrackIDs) == 0 {
		return protocol.PlaylistDetailResponse{
			Playlist: plMeta,
			Tracks:   c.convertTracks(detail.Playlist.Tracks, false),
		}, nil
	}

	byID := make(map[int64]rawTrack, len(detail.Playlist.TrackIDs))
	for _, rt := range detail.Playlist.Tracks {
		if rt.ID != 0 {
			byID[rt.ID] = rt
		}
	}

	orderedIDs := make([]int64, 0, len(detail.Playlist.TrackIDs))
	uniqueIDs := make([]int64, 0, len(detail.Playlist.TrackIDs))
	seen := make(map[int64]bool, len(detail.Playlist.TrackIDs))
	for _, item := range detail.Playlist.TrackIDs {
		if item.ID == 0 {
			continue
		}
		orderedIDs = append(orderedIDs, item.ID)
		if !seen[item.ID] {
			seen[item.ID] = true
			if _, exists := byID[item.ID]; !exists {
				uniqueIDs = append(uniqueIDs, item.ID)
			}
		}
	}

	for start := 0; start < len(uniqueIDs); start += songDetailChunkSize {
		end := start + songDetailChunkSize
		if end > len(uniqueIDs) {
			end = len(uniqueIDs)
		}
		chunk := uniqueIDs[start:end]
		cParam, idsParam := buildSongDetailParams(chunk)
		dCode, dBody, dErr := c.callWeapi("https://music.163.com/weapi/v3/song/detail", map[string]any{
			"c":   cParam,
			"ids": idsParam,
		}, &http.Cookie{Name: "os", Value: "pc"})
		if dErr != nil {
			return protocol.PlaylistDetailResponse{}, dErr
		}
		if dCode != 200 {
			return protocol.PlaylistDetailResponse{}, apiError("song detail failed", dCode, dBody)
		}
		var songsResp struct {
			Songs []rawTrack `json:"songs"`
		}
		if err := json.Unmarshal(dBody, &songsResp); err != nil {
			return protocol.PlaylistDetailResponse{}, err
		}
		for _, rt := range songsResp.Songs {
			if rt.ID != 0 {
				byID[rt.ID] = rt
			}
		}
	}

	out := make([]protocol.Track, 0, len(orderedIDs))
	for _, id := range orderedIDs {
		if rt, ok := byID[id]; ok {
			out = append(out, rt.toDTO(c.IsLiked))
		}
	}
	return protocol.PlaylistDetailResponse{
		Playlist: plMeta,
		Tracks:   out,
	}, nil
}

func (c *Client) CloudTracks(limit, offset int) (protocol.CloudResponse, error) {
	return c.CloudTracksCtx(context.Background(), limit, offset)
}

func (c *Client) CloudTracksCtx(ctx context.Context, limit, offset int) (protocol.CloudResponse, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if limit <= 0 {
		limit = 200
	}
	if offset < 0 {
		offset = 0
	}
	epoch := c.currentAuthEpoch()
	code, body, err := c.callWeapiCtx(ctx, "https://music.163.com/weapi/v1/cloud/get", map[string]any{
		"limit":  limit,
		"offset": offset,
	}, &http.Cookie{Name: "os", Value: "pc"}, &http.Cookie{Name: "appver", Value: "8.10.90"})
	if err != nil {
		return protocol.CloudResponse{}, err
	}
	if code != 200 {
		return protocol.CloudResponse{}, apiError("user cloud failed", code, body)
	}
	var payload struct {
		Count   int  `json:"count"`
		HasMore bool `json:"hasMore"`
		Data    []struct {
			SongID     int64     `json:"songId"`
			SongName   string    `json:"songName"`
			Artist     string    `json:"artist"`
			Album      string    `json:"album"`
			FileName   string    `json:"fileName"`
			SimpleSong *rawTrack `json:"simpleSong"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return protocol.CloudResponse{}, err
	}
	tracks := make([]protocol.Track, 0, len(payload.Data))
	for _, item := range payload.Data {
		var t protocol.Track
		if item.SimpleSong != nil {
			t = item.SimpleSong.toDTO(c.IsLiked)
		}
		if item.SongID != 0 {
			t.CloudSongID = item.SongID
		}
		if t.ID == 0 {
			t.ID = item.SongID
		}
		fileName := strings.TrimSpace(item.FileName)
		t.FileName = fileName
		if t.Name == "" || t.Name == "未知" {
			if sn := strings.TrimSpace(item.SongName); sn != "" {
				t.Name = sn
			}
		}
		if t.Artist == "" || t.Artist == "未知" {
			if ar := strings.TrimSpace(item.Artist); ar != "" && ar != "未知" {
				t.Artist = ar
			}
		}
		if t.Album == "" || t.Album == "未知" {
			if al := strings.TrimSpace(item.Album); al != "" && al != "未知" {
				t.Album = al
			}
		}
		if fileName != "" && (t.Name == "" || t.Name == "未知" || t.Artist == "" || t.Artist == "未知") {
			fnArtist, fnTitle := parseArtistTitleFromFileName(fileName)
			if (t.Name == "" || t.Name == "未知") && fnTitle != "" {
				t.Name = fnTitle
			}
			if (t.Artist == "" || t.Artist == "未知") && fnArtist != "" {
				t.Artist = fnArtist
			}
		}
		t.IsCloud = true
		t.Liked = c.IsLiked(t.ID)
		if t.ID != 0 {
			tracks = append(tracks, t)
		}
	}
	c.ingestCloudTracks(epoch, tracks)
	return protocol.CloudResponse{
		Total:   payload.Count,
		HasMore: payload.HasMore,
		Tracks:  tracks,
	}, nil
}

func (c *Client) Search(query string, searchType, limit, offset int) (protocol.SearchResponse, error) {
	if searchType == 0 {
		searchType = 1
	}
	if limit <= 0 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}
	code, body, err := c.callWeapi("https://music.163.com/weapi/cloudsearch/pc", map[string]any{
		"s":      query,
		"type":   searchType,
		"limit":  limit,
		"offset": offset,
		"total":  true,
	})
	if err != nil {
		return protocol.SearchResponse{}, err
	}
	if code != 200 {
		return protocol.SearchResponse{}, apiError("search failed", code, body)
	}

	switch searchType {
	case 1000:
		var payload struct {
			Result struct {
				Playlists []rawPlaylist `json:"playlists"`
			} `json:"result"`
		}
		if err := json.Unmarshal(body, &payload); err != nil {
			return protocol.SearchResponse{}, err
		}
		return protocol.SearchResponse{
			Playlists: convertPlaylists(payload.Result.Playlists),
		}, nil
	case 10:
		var payload struct {
			Result struct {
				Albums []rawAlbum `json:"albums"`
			} `json:"result"`
		}
		if err := json.Unmarshal(body, &payload); err != nil {
			return protocol.SearchResponse{}, err
		}
		albums := make([]protocol.Album, 0, len(payload.Result.Albums))
		for _, a := range payload.Result.Albums {
			albums = append(albums, a.toDTO())
		}
		return protocol.SearchResponse{Albums: albums}, nil
	case 100:
		var payload struct {
			Result struct {
				Artists []rawArtist `json:"artists"`
			} `json:"result"`
		}
		if err := json.Unmarshal(body, &payload); err != nil {
			return protocol.SearchResponse{}, err
		}
		artists := make([]protocol.Artist, 0, len(payload.Result.Artists))
		for _, a := range payload.Result.Artists {
			artists = append(artists, a.toDTO())
		}
		return protocol.SearchResponse{Artists: artists}, nil
	default:
		var payload struct {
			Result struct {
				Songs []rawTrack `json:"songs"`
			} `json:"result"`
		}
		if err := json.Unmarshal(body, &payload); err != nil {
			return protocol.SearchResponse{}, err
		}
		return protocol.SearchResponse{
			Songs: c.convertTracks(payload.Result.Songs, false),
		}, nil
	}
}

func (c *Client) ManipulatePlaylist(op string, pid, trackID int64) error {
	if op != "add" && op != "del" {
		return fmt.Errorf("invalid playlist op %q", op)
	}
	if pid <= 0 {
		return fmt.Errorf("invalid playlist id %d", pid)
	}
	if trackID <= 0 {
		return fmt.Errorf("invalid track id %d", trackID)
	}
	trackIDsParam := fmt.Sprintf("[%d]", trackID)
	code, body, err := c.callWeapi("https://music.163.com/weapi/playlist/manipulate/tracks", map[string]any{
		"op":       op,
		"pid":      pid,
		"trackIds": trackIDsParam,
		"imme":     "true",
	}, &http.Cookie{Name: "os", Value: "pc"})
	if err != nil {
		return err
	}
	if code == 512 {
		// Some NetEase endpoints require duplicated single-track array on older accounts.
		code, body, err = c.callWeapi("https://music.163.com/weapi/playlist/manipulate/tracks", map[string]any{
			"op":       op,
			"pid":      pid,
			"trackIds": fmt.Sprintf("[%d,%d]", trackID, trackID),
			"imme":     "true",
		}, &http.Cookie{Name: "os", Value: "pc"})
		if err != nil {
			return err
		}
	}
	if code != 200 {
		return apiError("playlist op failed", code, body)
	}
	return nil
}

func (c *Client) CreatePlaylist(name string, privacy bool) (protocol.Playlist, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return protocol.Playlist{}, fmt.Errorf("playlist name cannot be empty")
	}
	priv := "0"
	if privacy {
		priv = "10"
	}
	code, body, err := c.callWeapi("https://music.163.com/weapi/playlist/create", map[string]any{
		"name":    name,
		"privacy": priv,
	}, &http.Cookie{Name: "os", Value: "pc"})
	if err != nil {
		return protocol.Playlist{}, err
	}
	if code != 200 {
		return protocol.Playlist{}, apiError("create playlist failed", code, body)
	}
	var payload struct {
		ID       int64       `json:"id"`
		Playlist rawPlaylist `json:"playlist"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return protocol.Playlist{}, err
	}
	pl := payload.Playlist.toDTO()
	if pl.ID == 0 {
		pl.ID = payload.ID
	}
	if pl.Name == "" {
		pl.Name = name
	}
	return pl, nil
}

func (c *Client) DeletePlaylist(pid int64) error {
	if pid <= 0 {
		return fmt.Errorf("invalid playlist id %d", pid)
	}
	code, body, err := c.callWeapi("https://music.163.com/weapi/playlist/remove", map[string]any{
		"ids": fmt.Sprintf("[%d]", pid),
	}, &http.Cookie{Name: "os", Value: "pc"})
	if err != nil {
		return err
	}
	if code != 200 {
		return apiError("delete playlist failed", code, body)
	}
	return nil
}

func (c *Client) RecommendSongs() ([]protocol.Track, error) {
	code, body, err := c.callWeapi("https://music.163.com/weapi/v3/discovery/recommend/songs", map[string]any{},
		&http.Cookie{Name: "os", Value: "ios"},
	)
	if err != nil {
		return nil, err
	}
	if code != 200 {
		return nil, apiError("recommend songs failed", code, body)
	}
	var payload struct {
		Data struct {
			DailySongs []rawTrack `json:"dailySongs"`
		} `json:"data"`
		Recommend []rawTrack `json:"recommend"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, err
	}
	raw := payload.Data.DailySongs
	if len(raw) == 0 {
		raw = payload.Recommend
	}
	return c.convertTracks(raw, false), nil
}

func (c *Client) RecommendPlaylists() ([]protocol.Playlist, error) {
	var out []protocol.Playlist
	seen := make(map[int64]bool)
	appendUnique := func(items []rawPlaylist) {
		for _, p := range items {
			if p.ID == 0 || seen[p.ID] {
				continue
			}
			seen[p.ID] = true
			out = append(out, p.toDTO())
		}
	}

	var firstErr error
	if c.HasLoginCookie() {
		code, body, err := c.callWeapi("https://music.163.com/weapi/v1/discovery/recommend/resource", map[string]any{})
		if err != nil {
			firstErr = err
		} else if code != 200 {
			firstErr = apiError("recommend resource failed", code, body)
		} else {
			var payload struct {
				Recommend []rawPlaylist `json:"recommend"`
			}
			if err := json.Unmarshal(body, &payload); err != nil {
				firstErr = err
			} else {
				appendUnique(payload.Recommend)
			}
		}
	}

	if len(out) < 12 {
		code, body, err := c.callWeapi("https://music.163.com/weapi/personalized/playlist", map[string]any{
			"limit": 30,
			"order": "true",
			"n":     1000,
		}, &http.Cookie{Name: "os", Value: "pc"})
		if err != nil {
			if len(out) == 0 {
				if firstErr != nil {
					return nil, firstErr
				}
				return nil, err
			}
		} else if code != 200 {
			if len(out) == 0 {
				if firstErr != nil {
					return nil, firstErr
				}
				return nil, apiError("personalized playlists failed", code, body)
			}
		} else {
			var payload struct {
				Result []rawPlaylist `json:"result"`
			}
			if err := json.Unmarshal(body, &payload); err != nil {
				if len(out) == 0 {
					return nil, err
				}
			} else {
				appendUnique(payload.Result)
			}
		}
	}

	return out, nil
}

func (c *Client) PersonalFM() ([]protocol.Track, error) {
	code, body, err := c.callWeapi("https://music.163.com/weapi/v1/radio/get", map[string]any{})
	if err != nil {
		return nil, err
	}
	if code != 200 {
		return nil, apiError("personal fm failed", code, body)
	}
	var payload struct {
		Data []rawTrack `json:"data"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, err
	}
	return c.convertTracks(payload.Data, false), nil
}

func (c *Client) Toplists() ([]protocol.Playlist, error) {
	code, body, err := c.callWeapi("https://music.163.com/weapi/toplist", map[string]any{})
	if err != nil {
		return nil, err
	}
	if code != 200 {
		return nil, apiError("toplists failed", code, body)
	}
	var payload struct {
		List []rawPlaylist `json:"list"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, err
	}
	return convertPlaylists(payload.List), nil
}

func (c *Client) ExplorePlaylists(cat string, limit, offset int) ([]protocol.Playlist, error) {
	if strings.TrimSpace(cat) == "" {
		cat = "全部"
	}
	if limit <= 0 {
		limit = 30
	}
	if offset < 0 {
		offset = 0
	}
	code, body, err := c.callWeapi("https://music.163.com/weapi/playlist/list", map[string]any{
		"cat":    cat,
		"order":  "hot",
		"limit":  limit,
		"offset": offset,
		"total":  true,
	})
	if err != nil {
		return nil, err
	}
	if code != 200 {
		return nil, apiError("explore playlists failed", code, body)
	}
	var payload struct {
		Playlists []rawPlaylist `json:"playlists"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, err
	}
	return convertPlaylists(payload.Playlists), nil
}

func (c *Client) AlbumDetail(albumID int64) (protocol.AlbumDetailResponse, error) {
	if albumID <= 0 {
		return protocol.AlbumDetailResponse{}, fmt.Errorf("invalid album id %d", albumID)
	}
	api := fmt.Sprintf("https://music.163.com/weapi/v1/album/%d", albumID)
	code, body, err := c.callWeapi(api, map[string]any{})
	if err != nil {
		return protocol.AlbumDetailResponse{}, err
	}
	if code != 200 {
		return protocol.AlbumDetailResponse{}, apiError("album detail failed", code, body)
	}
	var payload struct {
		Album rawAlbum   `json:"album"`
		Songs []rawTrack `json:"songs"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return protocol.AlbumDetailResponse{}, err
	}
	alb := payload.Album.toDTO()
	if c.HasLoginCookie() {
		if sub, err := c.AlbumDynamic(albumID); err == nil {
			alb.Subscribed = sub
		}
	}
	tracks := c.convertTracks(payload.Songs, false)
	for i := range tracks {
		if tracks[i].PicURL == "" {
			tracks[i].PicURL = alb.PicURL
		}
		if tracks[i].Album == "" {
			tracks[i].Album = alb.Name
		}
		if tracks[i].AlbumID == 0 {
			tracks[i].AlbumID = alb.ID
		}
	}
	return protocol.AlbumDetailResponse{
		Album:  alb,
		Tracks: tracks,
	}, nil
}

func (c *Client) AlbumDynamic(albumID int64) (bool, error) {
	if albumID <= 0 {
		return false, fmt.Errorf("invalid album id %d", albumID)
	}
	code, body, err := c.callWeapi("https://music.163.com/weapi/album/detail/dynamic", map[string]any{
		"id": albumID,
	})
	if err != nil {
		return false, err
	}
	if code != 200 {
		return false, apiError("album dynamic failed", code, body)
	}
	var payload struct {
		IsSub bool `json:"isSub"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return false, err
	}
	return payload.IsSub, nil
}

func (c *Client) SubscribedAlbums(limit, offset int) ([]protocol.Album, error) {
	if limit <= 0 {
		limit = 100
	}
	if offset < 0 {
		offset = 0
	}
	paginate := offset == 0 && limit >= 100
	pageLimit := limit
	if paginate && pageLimit > 100 {
		pageLimit = 100
	}
	const maxItems = 2000
	var out []protocol.Album
	seen := make(map[int64]bool)
	for curOffset := offset; ; curOffset += pageLimit {
		code, body, err := c.callWeapi("https://music.163.com/weapi/album/sublist", map[string]any{
			"limit":  pageLimit,
			"offset": curOffset,
			"total":  true,
		})
		if err != nil {
			return nil, err
		}
		if code != 200 {
			return nil, apiError("subscribed albums failed", code, body)
		}
		var payload struct {
			HasMore bool       `json:"hasMore"`
			Data    []rawAlbum `json:"data"`
		}
		if err := json.Unmarshal(body, &payload); err != nil {
			return nil, err
		}
		added := 0
		for _, a := range payload.Data {
			if a.ID != 0 {
				if seen[a.ID] {
					continue
				}
				seen[a.ID] = true
			}
			dto := a.toDTO()
			dto.Subscribed = true
			out = append(out, dto)
			added++
		}
		if !paginate || !payload.HasMore || len(payload.Data) == 0 || added == 0 || curOffset+pageLimit >= maxItems || len(out) >= maxItems {
			break
		}
	}
	return out, nil
}

func (c *Client) SubAlbum(albumID int64, subscribe bool) error {
	if albumID <= 0 {
		return fmt.Errorf("invalid album id %d", albumID)
	}
	action := "unsub"
	if subscribe {
		action = "sub"
	}
	code, body, err := c.callWeapi("https://music.163.com/weapi/album/"+action, map[string]any{
		"id": albumID,
	})
	if err != nil {
		return err
	}
	if code != 200 {
		return apiError("album sub failed", code, body)
	}
	return nil
}

func (c *Client) ArtistDetail(artistID int64) (protocol.ArtistDetailResponse, error) {
	if artistID <= 0 {
		return protocol.ArtistDetailResponse{}, fmt.Errorf("invalid artist id %d", artistID)
	}
	var albums []protocol.Album
	albDone := make(chan struct{})
	go func() {
		defer close(albDone)
		if res, err := c.ArtistAlbums(artistID, 50, 0); err == nil {
			albums = res
		}
	}()

	api := fmt.Sprintf("https://music.163.com/weapi/v1/artist/%d", artistID)
	code, body, err := c.callWeapi(api, map[string]any{
		"id": artistID,
	})
	<-albDone
	if err != nil {
		return protocol.ArtistDetailResponse{}, err
	}
	if code != 200 {
		return protocol.ArtistDetailResponse{}, apiError("artist detail failed", code, body)
	}
	var payload struct {
		Artist   rawArtist  `json:"artist"`
		HotSongs []rawTrack `json:"hotSongs"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return protocol.ArtistDetailResponse{}, err
	}
	return protocol.ArtistDetailResponse{
		Artist: payload.Artist.toDTO(),
		Tracks: c.convertTracks(payload.HotSongs, false),
		Albums: albums,
	}, nil
}

func (c *Client) ArtistAlbums(artistID int64, limit, offset int) ([]protocol.Album, error) {
	if artistID <= 0 {
		return nil, fmt.Errorf("invalid artist id %d", artistID)
	}
	if limit <= 0 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}
	api := fmt.Sprintf("https://music.163.com/weapi/artist/albums/%d", artistID)
	code, body, err := c.callWeapi(api, map[string]any{
		"limit":  limit,
		"offset": offset,
		"total":  true,
	})
	if err != nil {
		return nil, err
	}
	if code != 200 {
		return nil, apiError("artist albums failed", code, body)
	}
	var payload struct {
		HotAlbums []rawAlbum `json:"hotAlbums"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, err
	}
	out := make([]protocol.Album, 0, len(payload.HotAlbums))
	for _, a := range payload.HotAlbums {
		out = append(out, a.toDTO())
	}
	return out, nil
}

func (c *Client) SubscribedArtists(limit, offset int) ([]protocol.Artist, error) {
	if limit <= 0 {
		limit = 100
	}
	if offset < 0 {
		offset = 0
	}
	paginate := offset == 0 && limit >= 100
	pageLimit := limit
	if paginate && pageLimit > 100 {
		pageLimit = 100
	}
	const maxItems = 2000
	var out []protocol.Artist
	seen := make(map[int64]bool)
	for curOffset := offset; ; curOffset += pageLimit {
		code, body, err := c.callWeapi("https://music.163.com/weapi/artist/sublist", map[string]any{
			"limit":  pageLimit,
			"offset": curOffset,
			"total":  true,
		})
		if err != nil {
			return nil, err
		}
		if code != 200 {
			return nil, apiError("subscribed artists failed", code, body)
		}
		var payload struct {
			HasMore bool        `json:"hasMore"`
			More    bool        `json:"more"`
			Data    []rawArtist `json:"data"`
		}
		if err := json.Unmarshal(body, &payload); err != nil {
			return nil, err
		}
		added := 0
		for _, a := range payload.Data {
			if a.ID != 0 {
				if seen[a.ID] {
					continue
				}
				seen[a.ID] = true
			}
			dto := a.toDTO()
			dto.Followed = true
			out = append(out, dto)
			added++
		}
		hasMore := payload.HasMore || payload.More
		if !paginate || !hasMore || len(payload.Data) == 0 || added == 0 || curOffset+pageLimit >= maxItems || len(out) >= maxItems {
			break
		}
	}
	return out, nil
}

func (c *Client) SubArtist(artistID int64, follow bool) error {
	if artistID <= 0 {
		return fmt.Errorf("invalid artist id %d", artistID)
	}
	action := "unsub"
	if follow {
		action = "sub"
	}
	code, body, err := c.callWeapi("https://music.163.com/weapi/artist/"+action, map[string]any{
		"artistId":  artistID,
		"artistIds": fmt.Sprintf("[%d]", artistID),
	})
	if err != nil {
		return err
	}
	if code != 200 {
		return apiError("artist sub failed", code, body)
	}
	return nil
}

func buildQualityCascade(preferred string) []string {
	pref := strings.ToLower(strings.TrimSpace(preferred))
	startIdx := -1
	for i, tier := range allQualityTiers {
		if tier == pref {
			startIdx = i
			break
		}
	}
	if startIdx < 0 {
		// Default to exhigh if preferred is empty or unrecognized.
		startIdx = 5
	}
	out := make([]string, 0, len(allQualityTiers))
	seen := make(map[string]bool, len(allQualityTiers))
	for _, tier := range allQualityTiers[startIdx:] {
		if !seen[tier] {
			seen[tier] = true
			out = append(out, tier)
		}
	}
	for _, fallback := range []string{"lossless", "exhigh", "higher", "standard"} {
		if !seen[fallback] {
			seen[fallback] = true
			out = append(out, fallback)
		}
	}
	return out
}

func isPlayableAudioType(typ, rawURL string) (string, bool) {
	t := strings.ToLower(strings.TrimSpace(typ))
	switch t {
	case "mp3", "flac", "ogg", "wav", "m4a", "aac", "wma", "opus", "ape":
		return t, true
	case "mp4":
		return "m4a", true
	case "asf":
		return "wma", true
	case "":
		u := strings.ToLower(rawURL)
		if idx := strings.IndexByte(u, '?'); idx >= 0 {
			u = u[:idx]
		}
		switch {
		case strings.HasSuffix(u, ".flac"):
			return "flac", true
		case strings.HasSuffix(u, ".mp3"):
			return "mp3", true
		case strings.HasSuffix(u, ".ogg"):
			return "ogg", true
		case strings.HasSuffix(u, ".wav"):
			return "wav", true
		case strings.HasSuffix(u, ".m4a"), strings.HasSuffix(u, ".mp4"):
			return "m4a", true
		case strings.HasSuffix(u, ".aac"):
			return "aac", true
		case strings.HasSuffix(u, ".wma"), strings.HasSuffix(u, ".asf"):
			return "wma", true
		case strings.HasSuffix(u, ".opus"):
			return "opus", true
		case strings.HasSuffix(u, ".ape"):
			return "ape", true
		default:
			return "", false
		}
	default:
		return t, false
	}
}

type rawResolvedStreamItem struct {
	URL           string          `json:"url"`
	Type          string          `json:"type"`
	Level         string          `json:"level"`
	FreeTrialInfo json.RawMessage `json:"freeTrialInfo"`
	Gain          float64         `json:"gain"`
	Peak          *float64        `json:"peak"`
	ClosedGain    float64         `json:"closedGain"`
	ClosedPeak    float64         `json:"closedPeak"`
}

func decodeResolvedStream(body []byte, fallbackQuality string) (protocol.ResolvedStream, bool) {
	stream, _, ok := decodeResolvedStreamWithReason(body, fallbackQuality)
	return stream, ok
}

func decodeResolvedStreamWithReason(body []byte, fallbackQuality string) (protocol.ResolvedStream, string, bool) {
	var payload struct {
		Data json.RawMessage `json:"data"`
		rawResolvedStreamItem
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return protocol.ResolvedStream{}, "", false
	}

	var candidates []rawResolvedStreamItem
	rawData := bytes.TrimSpace(payload.Data)
	switch {
	case len(rawData) > 0 && rawData[0] == '[':
		var arr []rawResolvedStreamItem
		if err := json.Unmarshal(rawData, &arr); err == nil {
			candidates = append(candidates, arr...)
		}
	case len(rawData) > 0 && rawData[0] == '{':
		var single rawResolvedStreamItem
		if err := json.Unmarshal(rawData, &single); err == nil {
			candidates = append(candidates, single)
		}
	}
	if len(candidates) == 0 && payload.URL != "" {
		candidates = append(candidates, payload.rawResolvedStreamItem)
	}

	var rejectedType string
	for _, item := range candidates {
		if strings.TrimSpace(item.URL) == "" {
			continue
		}
		ext, ok := isPlayableAudioType(item.Type, item.URL)
		if !ok {
			if rejectedType == "" {
				rejectedType = strings.ToLower(strings.TrimSpace(item.Type))
				if rejectedType == "" {
					rejectedType = "unknown"
				}
			}
			continue
		}
		actualQuality := strings.TrimSpace(item.Level)
		if actualQuality == "" {
			actualQuality = fallbackQuality
		}
		ft := bytes.TrimSpace(item.FreeTrialInfo)
		isTrial := len(ft) > 0 && string(ft) != "null"

		var (
			gainDB      float64
			peak        float64
			hasLoudness bool
		)
		itemPeak := 0.0
		if item.Peak != nil && *item.Peak > 0 {
			itemPeak = *item.Peak
		}
		if math.Abs(item.Gain) > 1e-4 {
			hasLoudness = true
			gainDB = item.Gain
			if itemPeak > 0 {
				peak = itemPeak
			} else if item.ClosedPeak > 0 {
				peak = item.ClosedPeak
			} else {
				peak = 1.0
			}
		} else if math.Abs(item.ClosedGain) > 1e-4 {
			hasLoudness = true
			gainDB = item.ClosedGain
			if item.ClosedPeak > 0 {
				peak = item.ClosedPeak
			} else if itemPeak > 0 {
				peak = itemPeak
			} else {
				peak = 1.0
			}
		}

		return protocol.ResolvedStream{
			URL:           item.URL,
			Ext:           ext,
			ActualQuality: actualQuality,
			IsTrial:       isTrial,
			GainDB:        gainDB,
			Peak:          peak,
			HasLoudness:   hasLoudness,
		}, "", true
	}
	return protocol.ResolvedStream{}, rejectedType, false
}

func isLosslessQualityTier(lvl string) bool {
	switch strings.ToLower(strings.TrimSpace(lvl)) {
	case "jymaster", "sky", "jyeffect", "hires", "lossless":
		return true
	default:
		return false
	}
}

func (c *Client) ResolveSongStream(ctx context.Context, songID int64, preferred string) (protocol.ResolvedStream, error) {
	return c.resolveSongStream(ctx, songID, preferred, false)
}

func (c *Client) resolveSongStream(ctx context.Context, songID int64, preferred string, isCloudHint bool) (protocol.ResolvedStream, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	levels := buildQualityCascade(preferred)
	idsJSON := fmt.Sprintf("[%d]", songID)
	pcCookies := []*http.Cookie{
		{Name: "os", Value: "pc"},
		{Name: "appver", Value: "8.10.90"},
	}

	var (
		bestTrial       protocol.ResolvedStream
		hasTrial        bool
		unsupportedType string
	)
	recordCandidate := func(stream protocol.ResolvedStream, rejected string, ok bool) bool {
		if ok {
			if !stream.IsTrial {
				return true
			}
			if !hasTrial {
				bestTrial = stream
				hasTrial = true
			}
			return false
		}
		if rejected != "" && unsupportedType == "" {
			unsupportedType = rejected
		}
		return false
	}

	// 1. Primary weapi player/url/v1 with os=pc & appver cookies.
	triedStandard := false
	for _, lvl := range levels {
		if err := ctx.Err(); err != nil {
			return protocol.ResolvedStream{}, err
		}
		if lvl == "standard" {
			triedStandard = true
		}
		encodeTypes := []string{"mp3"}
		if isLosslessQualityTier(lvl) {
			encodeTypes = []string{"flac", "mp3"}
		}
		var tierTrialOrDone bool
		for i, enc := range encodeTypes {
			if err := ctx.Err(); err != nil {
				return protocol.ResolvedStream{}, err
			}
			data := map[string]any{
				"ids":        idsJSON,
				"level":      lvl,
				"encodeType": enc,
			}
			if lvl == "sky" {
				data["immerseType"] = "c51"
			}
			code, body, err := c.callWeapiCtx(ctx, "https://music.163.com/weapi/song/enhance/player/url/v1", data, pcCookies...)
			if err != nil {
				if ctx.Err() != nil {
					return protocol.ResolvedStream{}, ctx.Err()
				}
				break
			}
			if code != 200 {
				break
			}
			stream, rejected, ok := decodeResolvedStreamWithReason(body, lvl)
			if recordCandidate(stream, rejected, ok) {
				return stream, nil
			}
			if ok && stream.IsTrial {
				tierTrialOrDone = true
				break
			}
			// Only retry encodeType=mp3 within the same lossless tier if an unsupported format (e.g. m4a) was returned.
			if rejected == "" && i == 0 {
				break
			}
		}
		// If we hit a 30s trial stream on a higher tier, skip redundant intermediate tiers and jump to "standard" (then legacy/EAPI)
		// to check if a non-trial stream exists without multiplying requests.
		if tierTrialOrDone && hasTrial {
			if !triedStandard && lvl != "standard" {
				if err := ctx.Err(); err != nil {
					return protocol.ResolvedStream{}, err
				}
				code, body, err := c.callWeapiCtx(ctx, "https://music.163.com/weapi/song/enhance/player/url/v1", map[string]any{
					"ids":        idsJSON,
					"level":      "standard",
					"encodeType": "mp3",
				}, pcCookies...)
				if err != nil && ctx.Err() != nil {
					return protocol.ResolvedStream{}, ctx.Err()
				}
				if err == nil && code == 200 {
					stream, rejected, ok := decodeResolvedStreamWithReason(body, "standard")
					if recordCandidate(stream, rejected, ok) {
						return stream, nil
					}
				}
			}
			break
		}
	}

	// 2. Legacy weapi player/url fallback (includes 128000 for lower-bitrate cloud uploads).
	brs := []int{320000, 128000}
	if isCloudHint || isLosslessQualityTier(preferred) {
		brs = []int{999000, 320000, 128000}
	}
	for _, br := range brs {
		if err := ctx.Err(); err != nil {
			return protocol.ResolvedStream{}, err
		}
		code, body, err := c.callWeapiCtx(ctx, "https://music.163.com/weapi/song/enhance/player/url", map[string]any{
			"ids": idsJSON,
			"br":  br,
		}, pcCookies...)
		if err != nil {
			if ctx.Err() != nil {
				return protocol.ResolvedStream{}, ctx.Err()
			}
			continue
		}
		if code != 200 {
			continue
		}
		fallbackQuality := "exhigh"
		if br >= 999000 {
			fallbackQuality = "lossless"
		} else if br <= 128000 {
			fallbackQuality = "standard"
		}
		stream, rejected, ok := decodeResolvedStreamWithReason(body, fallbackQuality)
		if recordCandidate(stream, rejected, ok) {
			return stream, nil
		}
	}

	// 3. EAPI player/download/cloud fallbacks.
	eapiLevel := strings.ToLower(strings.TrimSpace(preferred))
	if eapiLevel == "" {
		eapiLevel = "exhigh"
	}
	eapiEnc := "mp3"
	if isLosslessQualityTier(eapiLevel) {
		eapiEnc = "flac"
	}
	if err := ctx.Err(); err != nil {
		return protocol.ResolvedStream{}, err
	}
	if code, body, err := c.callEapiCtx(ctx, "/api/song/enhance/player/url/v1", "https://music.163.com/eapi/song/enhance/player/url/v1", map[string]any{
		"ids":        idsJSON,
		"level":      eapiLevel,
		"encodeType": eapiEnc,
	}); err != nil {
		if ctx.Err() != nil {
			return protocol.ResolvedStream{}, ctx.Err()
		}
	} else if code == 200 {
		stream, rejected, ok := decodeResolvedStreamWithReason(body, eapiLevel)
		if recordCandidate(stream, rejected, ok) {
			return stream, nil
		}
	}

	if err := ctx.Err(); err != nil {
		return protocol.ResolvedStream{}, err
	}
	if code, body, err := c.callEapiCtx(ctx, "/api/song/enhance/download/url/v1", "https://music.163.com/eapi/song/enhance/download/url/v1", map[string]any{
		"id":          strconv.FormatInt(songID, 10),
		"level":       eapiLevel,
		"immerseType": "c51",
	}); err != nil {
		if ctx.Err() != nil {
			return protocol.ResolvedStream{}, ctx.Err()
		}
	} else if code == 200 {
		stream, rejected, ok := decodeResolvedStreamWithReason(body, eapiLevel)
		if recordCandidate(stream, rejected, ok) {
			return stream, nil
		}
	}

	if isCloudHint || c.HasLoginCookie() {
		if err := ctx.Err(); err != nil {
			return protocol.ResolvedStream{}, err
		}
		if code, body, err := c.callEapiCtx(ctx, "/api/cloud/dowonload", "https://music.163.com/eapi/cloud/dowonload", map[string]any{
			"songId": strconv.FormatInt(songID, 10),
		}); err != nil {
			if ctx.Err() != nil {
				return protocol.ResolvedStream{}, ctx.Err()
			}
		} else if code == 200 {
			stream, rejected, ok := decodeResolvedStreamWithReason(body, eapiLevel)
			if recordCandidate(stream, rejected, ok) {
				return stream, nil
			}
		}
	}

	if err := ctx.Err(); err != nil {
		return protocol.ResolvedStream{}, err
	}
	if hasTrial {
		return bestTrial, nil
	}
	if unsupportedType != "" {
		return protocol.ResolvedStream{}, fmt.Errorf("song %d only returned unsupported audio format (%s)", songID, unsupportedType)
	}
	return protocol.ResolvedStream{}, fmt.Errorf("no playable URL returned for song %d", songID)
}

func (c *Client) SongURL(songID int64, preferred string) (string, string, error) {
	res, err := c.ResolveSongStream(context.Background(), songID, preferred)
	if err != nil {
		return "", "", err
	}
	return res.URL, res.Ext, nil
}

func (c *Client) Lyrics(songID int64) ([]protocol.LyricLine, error) {
	data := map[string]any{
		"id":  songID,
		"cp":  false,
		"tv":  0,
		"lv":  0,
		"rv":  0,
		"kv":  0,
		"yv":  0,
		"ytv": 0,
		"yrv": 0,
	}
	code, body, err := c.callWeapi("https://music.163.com/weapi/song/lyric/v1", data)
	if err != nil || code != 200 {
		code, body, err = c.callWeapi("https://music.163.com/weapi/song/lyric", map[string]any{
			"id": songID,
			"lv": -1,
			"kv": -1,
			"tv": -1,
		})
		if err != nil {
			return nil, err
		}
		if code != 200 {
			return nil, apiError("lyric request failed", code, body)
		}
	}
	var payload struct {
		LRC     struct{ Lyric string } `json:"lrc"`
		TLRC    struct{ Lyric string } `json:"tlyric"`
		Romaji  struct{ Lyric string } `json:"romalrc"`
		YRC     struct{ Lyric string } `json:"yrc"`
		YTLRC   struct{ Lyric string } `json:"ytlrc"`
		YRomaji struct{ Lyric string } `json:"yromalrc"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, err
	}
	lines := lyric.ParseAll(lyric.RawLyricPayload{
		YRC:        payload.YRC.Lyric,
		YTLRC:      payload.YTLRC.Lyric,
		YRomajiLRC: payload.YRomaji.Lyric,
		LRC:        payload.LRC.Lyric,
		TLRC:       payload.TLRC.Lyric,
		RomajiLRC:  payload.Romaji.Lyric,
	})
	return lines, nil
}

func (c *Client) convertTracks(raw []rawTrack, isCloud bool) []protocol.Track {
	out := make([]protocol.Track, 0, len(raw))
	for _, r := range raw {
		t := r.toDTO(c.IsLiked)
		t.IsCloud = isCloud
		if t.ID != 0 {
			out = append(out, t)
		}
	}
	return out
}

func convertPlaylists(raw []rawPlaylist) []protocol.Playlist {
	out := make([]protocol.Playlist, 0, len(raw))
	for _, p := range raw {
		if p.ID != 0 {
			out = append(out, p.toDTO())
		}
	}
	return out
}

func normalizeHTTPS(u string) string {
	if strings.HasPrefix(u, "http://") {
		return "https://" + strings.TrimPrefix(u, "http://")
	}
	return u
}

type rawPlaylist struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	CoverImgURL string `json:"coverImgUrl"`
	PicURL      string `json:"picUrl"`
	TrackCount  int    `json:"trackCount"`
	UserID      int64  `json:"userId"`
	Subscribed  bool   `json:"subscribed"`
	SpecialType int    `json:"specialType"`
	Creator     struct {
		UserID   int64  `json:"userId"`
		Nickname string `json:"nickname"`
	} `json:"creator"`
}

func (p rawPlaylist) toDTO() protocol.Playlist {
	cover := p.CoverImgURL
	if cover == "" {
		cover = p.PicURL
	}
	uid := p.UserID
	if uid == 0 {
		uid = p.Creator.UserID
	}
	return protocol.Playlist{
		ID:          p.ID,
		Name:        p.Name,
		CoverURL:    normalizeHTTPS(cover),
		TrackCount:  p.TrackCount,
		Creator:     p.Creator.Nickname,
		UserID:      uid,
		Subscribed:  p.Subscribed,
		SpecialType: p.SpecialType,
	}
}

type rawAlbum struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	PicURL      string `json:"picUrl"`
	Size        int    `json:"size"`
	PublishTime int64  `json:"publishTime"`
	Description string `json:"description"`
	Artist      struct {
		ID   int64  `json:"id"`
		Name string `json:"name"`
	} `json:"artist"`
	Artists []struct {
		ID   int64  `json:"id"`
		Name string `json:"name"`
	} `json:"artists"`
}

func (a rawAlbum) toDTO() protocol.Album {
	names := make([]string, 0, len(a.Artists))
	var artistID int64
	for _, ar := range a.Artists {
		if ar.Name != "" {
			names = append(names, ar.Name)
		}
		if artistID == 0 && ar.ID > 0 {
			artistID = ar.ID
		}
	}
	if len(names) == 0 && a.Artist.Name != "" {
		names = append(names, a.Artist.Name)
	}
	if artistID == 0 && a.Artist.ID > 0 {
		artistID = a.Artist.ID
	}
	return protocol.Album{
		ID:          a.ID,
		Name:        a.Name,
		Artist:      strings.Join(names, " / "),
		ArtistID:    artistID,
		PicURL:      normalizeHTTPS(a.PicURL),
		Size:        a.Size,
		PublishMs:   a.PublishTime,
		Description: strings.TrimSpace(a.Description),
	}
}

type rawArtist struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	PicURL    string `json:"picUrl"`
	Img1v1URL string `json:"img1v1Url"`
	AlbumSize int    `json:"albumSize"`
	MusicSize int    `json:"musicSize"`
	BriefDesc string `json:"briefDesc"`
	Followed  bool   `json:"followed"`
}

func (a rawArtist) toDTO() protocol.Artist {
	pic := a.PicURL
	if pic == "" {
		pic = a.Img1v1URL
	}
	return protocol.Artist{
		ID:        a.ID,
		Name:      a.Name,
		PicURL:    normalizeHTTPS(pic),
		AlbumSize: a.AlbumSize,
		MusicSize: a.MusicSize,
		BriefDesc: strings.TrimSpace(a.BriefDesc),
		Followed:  a.Followed,
	}
}

type rawTrack struct {
	ID    int64    `json:"id"`
	Name  string   `json:"name"`
	Alia  []string `json:"alia"`
	Alias []string `json:"alias"`
	Tns   []string `json:"tns"`
	Dt    int64    `json:"dt"`
	Ar    []struct {
		ID   int64  `json:"id"`
		Name string `json:"name"`
	} `json:"ar"`
	Al struct {
		ID     int64  `json:"id"`
		Name   string `json:"name"`
		PicURL string `json:"picUrl"`
	} `json:"al"`
	// Alternate search/FM field names if API returns older shape
	Duration int64 `json:"duration"`
	Artists  []struct {
		ID   int64  `json:"id"`
		Name string `json:"name"`
	} `json:"artists"`
	Album struct {
		ID     int64  `json:"id"`
		Name   string `json:"name"`
		PicURL string `json:"picUrl"`
	} `json:"album"`
}

func joinUniqueNonEmpty(lists ...[]string) string {
	var out []string
	seen := make(map[string]struct{})
	for _, list := range lists {
		for _, raw := range list {
			s := strings.TrimSpace(raw)
			if s == "" {
				continue
			}
			if _, ok := seen[s]; ok {
				continue
			}
			seen[s] = struct{}{}
			out = append(out, s)
		}
	}
	return strings.Join(out, " / ")
}

func (t rawTrack) toDTO(isLiked func(int64) bool) protocol.Track {
	artists := make([]string, 0, len(t.Ar)+len(t.Artists))
	briefs := make([]protocol.ArtistBrief, 0, len(t.Ar)+len(t.Artists))
	for _, a := range t.Ar {
		if a.Name != "" {
			artists = append(artists, a.Name)
			briefs = append(briefs, protocol.ArtistBrief{ID: a.ID, Name: a.Name})
		}
	}
	if len(artists) == 0 {
		for _, a := range t.Artists {
			if a.Name != "" {
				artists = append(artists, a.Name)
				briefs = append(briefs, protocol.ArtistBrief{ID: a.ID, Name: a.Name})
			}
		}
	}
	dur := t.Dt
	if dur == 0 {
		dur = t.Duration
	}
	alb := t.Al.Name
	if alb == "" {
		alb = t.Album.Name
	}
	albID := t.Al.ID
	if albID == 0 {
		albID = t.Album.ID
	}
	pic := t.Al.PicURL
	if pic == "" {
		pic = t.Album.PicURL
	}
	liked := false
	if isLiked != nil {
		liked = isLiked(t.ID)
	}
	return protocol.Track{
		ID:         t.ID,
		Name:       t.Name,
		Alias:      joinUniqueNonEmpty(t.Alia, t.Alias, t.Tns),
		Artist:     strings.Join(artists, " / "),
		Artists:    briefs,
		Album:      alb,
		AlbumID:    albID,
		PicURL:     normalizeHTTPS(pic),
		DurationMs: dur,
		Liked:      liked,
	}
}

// PlayReport holds fields sent to NetEase's listening history / statistics endpoint.
type PlayReport struct {
	SongID     int64
	SourceType string
	SourceID   int64
	PlayedSec  int64
	EndType    string // playend | ui | interrupt | exception
}

// MapPlaySourceToWeblog translates a protocol.PlaySource into NetEase weblog sourceType/sourceId values.
func MapPlaySourceToWeblog(src *protocol.PlaySource) (string, int64) {
	if src == nil {
		return "list", 0
	}
	switch strings.ToLower(strings.TrimSpace(src.Kind)) {
	case "playlist", "toplist", "explore", "intelligence":
		return "list", src.ID
	case "album":
		return "album", src.ID
	case "daily":
		return "dailySongRecommend", 0
	case "fm":
		return "userfm", 0
	case "artist":
		return "artist", src.ID
	default:
		return "list", src.ID
	}
}

func (c *Client) weblogAPIURL() string {
	const base = "https://clientlogusf.music.163.com/weapi/feedback/weblog"
	csrf := util.GetCsrfToken(c.cookieJar())
	if csrf == "" {
		return base
	}
	return base + "?csrf_token=" + url.QueryEscape(csrf)
}

func buildPlayStartLogs(songID, sourceID int64) []map[string]any {
	content := ""
	if sourceID > 0 {
		content = "id=" + strconv.FormatInt(sourceID, 10)
	}
	return []map[string]any{
		{
			"action": "startplay",
			"json": map[string]any{
				"id":          songID,
				"type":        "song",
				"content":     content,
				"mainsite":    "1",
				"mainsiteWeb": "1",
			},
		},
	}
}

func buildPlayEndLogs(rep PlayReport) []map[string]any {
	endType := strings.TrimSpace(rep.EndType)
	if endType == "" {
		endType = "playend"
	}
	sourceType := strings.TrimSpace(rep.SourceType)
	if sourceType == "" {
		sourceType = "list"
	}
	playedSec := rep.PlayedSec
	if playedSec < 0 {
		playedSec = 0
	}
	jsonData := map[string]any{
		"type":        "song",
		"wifi":        1,
		"download":    0,
		"id":          rep.SongID,
		"time":        playedSec,
		"end":         endType,
		"source":      sourceType,
		"mainsite":    "1",
		"mainsiteWeb": "1",
		"content":     "",
	}
	if rep.SourceID > 0 {
		sidStr := strconv.FormatInt(rep.SourceID, 10)
		jsonData["sourceId"] = sidStr
		jsonData["content"] = "id=" + sidStr
	}
	return []map[string]any{
		{
			"action": "play",
			"json":   jsonData,
		},
	}
}

func (c *Client) ReportPlayStart(ctx context.Context, songID int64, sourceType string, sourceID int64) error {
	if songID <= 0 || !c.HasLoginCookie() {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	rawLogs, err := json.Marshal(buildPlayStartLogs(songID, sourceID))
	if err != nil {
		return err
	}
	code, body, err := c.callWeapiCtx(ctx, c.weblogAPIURL(), map[string]any{
		"logs": string(rawLogs),
	}, &http.Cookie{Name: "os", Value: "pc"})
	if err != nil {
		return err
	}
	if code != 200 {
		return apiError("report play start failed", code, body)
	}
	return nil
}

func (c *Client) ReportPlayEnd(ctx context.Context, rep PlayReport) error {
	if rep.SongID <= 0 || !c.HasLoginCookie() {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	rawLogs, err := json.Marshal(buildPlayEndLogs(rep))
	if err != nil {
		return err
	}
	code, body, err := c.callWeapiCtx(ctx, c.weblogAPIURL(), map[string]any{
		"logs": string(rawLogs),
	}, &http.Cookie{Name: "os", Value: "pc"})
	if err != nil {
		return err
	}
	if code != 200 {
		return apiError("report play end failed", code, body)
	}
	return nil
}

func (c *Client) RecentSongs(limit int) ([]protocol.Track, error) {
	if limit <= 0 {
		limit = 100
	} else if limit > 300 {
		limit = 300
	}
	code, body, err := c.callWeapi("https://music.163.com/weapi/play-record/song/list", map[string]any{
		"limit": strconv.Itoa(limit),
	}, &http.Cookie{Name: "os", Value: "pc"})
	if err != nil {
		return nil, err
	}
	if code != 200 {
		return nil, apiError("recent songs failed", code, body)
	}
	var payload struct {
		Data struct {
			List []struct {
				ResourceID string    `json:"resourceId"`
				PlayTime   int64     `json:"playTime"`
				Data       *rawTrack `json:"data"`
			} `json:"list"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, err
	}
	out := make([]protocol.Track, 0, len(payload.Data.List))
	seen := make(map[int64]bool, len(payload.Data.List))
	for _, item := range payload.Data.List {
		if item.Data == nil || item.Data.ID <= 0 || seen[item.Data.ID] {
			continue
		}
		seen[item.Data.ID] = true
		out = append(out, item.Data.toDTO(c.IsLiked))
		if len(out) >= limit {
			break
		}
	}
	return out, nil
}

func (c *Client) SubPlaylist(pid int64, subscribe bool) error {
	if pid <= 0 {
		return fmt.Errorf("invalid playlist id %d", pid)
	}
	action := "unsubscribe"
	if subscribe {
		action = "subscribe"
	}
	code, body, err := c.callWeapi("https://music.163.com/weapi/playlist/"+action, map[string]any{
		"id": pid,
	}, &http.Cookie{Name: "os", Value: "pc"})
	if err != nil {
		return err
	}
	if code != 200 {
		return apiError("playlist sub failed", code, body)
	}
	return nil
}

func (c *Client) IntelligenceList(songID, playlistID int64) ([]protocol.Track, error) {
	if songID <= 0 || playlistID <= 0 {
		return nil, fmt.Errorf("invalid intelligence parameters: song=%d playlist=%d", songID, playlistID)
	}
	sidStr := strconv.FormatInt(songID, 10)
	pidStr := strconv.FormatInt(playlistID, 10)
	code, body, err := c.callWeapi("https://music.163.com/weapi/playmode/intelligence/list", map[string]any{
		"songId":       sidStr,
		"type":         "fromPlayOne",
		"playlistId":   pidStr,
		"startMusicId": sidStr,
		"count":        "1",
	}, &http.Cookie{Name: "os", Value: "pc"})
	if err != nil {
		return nil, err
	}
	if code != 200 {
		return nil, apiError("intelligence list failed", code, body)
	}
	var payload struct {
		Data []struct {
			ID       int64     `json:"id"`
			SongInfo *rawTrack `json:"songInfo"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, err
	}
	out := make([]protocol.Track, 0, len(payload.Data))
	seen := make(map[int64]bool, len(payload.Data))
	for _, item := range payload.Data {
		if item.SongInfo == nil || item.SongInfo.ID <= 0 || seen[item.SongInfo.ID] {
			continue
		}
		seen[item.SongInfo.ID] = true
		out = append(out, item.SongInfo.toDTO(c.IsLiked))
	}
	return out, nil
}

func (c *Client) FMTrash(songID, playedSec int64) error {
	if songID <= 0 {
		return fmt.Errorf("invalid song id %d", songID)
	}
	if playedSec < 0 {
		playedSec = 0
	}
	apiURL := fmt.Sprintf("https://music.163.com/weapi/radio/trash/add?alg=RT&songId=%d&time=%d", songID, playedSec)
	code, body, err := c.callWeapi(apiURL, map[string]any{
		"songId": strconv.FormatInt(songID, 10),
	}, &http.Cookie{Name: "os", Value: "pc"})
	if err != nil {
		return err
	}
	if code != 200 {
		return apiError("fm trash failed", code, body)
	}
	return nil
}

func (c *Client) RefreshLogin(ctx context.Context) error {
	if !c.HasLoginCookie() {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	code, body, err := c.callWeapiCtx(ctx, "https://music.163.com/weapi/login/token/refresh", map[string]any{}, &http.Cookie{Name: "os", Value: "pc"})
	if err != nil {
		return err
	}
	if code != 200 {
		return apiError("refresh login failed", code, body)
	}
	return nil
}
