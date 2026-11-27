package netease

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestApplyProxyMode(t *testing.T) {
	origEnv := make(map[string]envValue, len(proxyEnvKeys))
	for k, v := range initialProxyEnv {
		origEnv[k] = v
	}
	t.Cleanup(func() {
		proxyMu.Lock()
		initialProxyEnv = origEnv
		proxyMu.Unlock()
		ApplyProxyMode("direct")
	})

	proxyMu.Lock()
	initialProxyEnv["HTTP_PROXY"] = envValue{val: "http://127.0.0.1:7897", set: true}
	initialProxyEnv["HTTPS_PROXY"] = envValue{val: "http://127.0.0.1:7897", set: true}
	proxyMu.Unlock()

	ApplyProxyMode("direct")
	if got := os.Getenv("HTTP_PROXY"); got != "" {
		t.Fatalf("expected HTTP_PROXY unset in direct mode, got %q", got)
	}
	if got := os.Getenv("HTTPS_PROXY"); got != "" {
		t.Fatalf("expected HTTPS_PROXY unset in direct mode, got %q", got)
	}
	if tr, ok := http.DefaultTransport.(*http.Transport); !ok || tr.Proxy != nil {
		t.Fatalf("expected DefaultTransport.Proxy == nil in direct mode")
	}

	ApplyProxyMode("system")
	if got := os.Getenv("HTTP_PROXY"); got != "http://127.0.0.1:7897" {
		t.Fatalf("expected HTTP_PROXY restored in system mode, got %q", got)
	}
	if tr, ok := http.DefaultTransport.(*http.Transport); !ok || tr.Proxy == nil {
		t.Fatalf("expected DefaultTransport.Proxy non-nil in system mode")
	}
}

func TestCallWeapiJSONNonJSONError(t *testing.T) {
	ApplyProxyMode("direct")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.WriteHeader(http.StatusBadGateway)
		_, _ = w.Write([]byte("<html><body>502 Bad Gateway</body></html>"))
	}))
	defer srv.Close()

	code, _, err := callWeapiJSON(srv.URL, map[string]any{"id": 123})
	if err == nil {
		t.Fatalf("expected error on HTML 502 response")
	}
	if code != http.StatusBadGateway {
		t.Fatalf("expected status 502, got %d", code)
	}
	if strings.Contains(err.Error(), "invalid character '<'") {
		t.Fatalf("unexpected raw json.Unmarshal '<' error: %v", err)
	}
	if !strings.Contains(err.Error(), "non-JSON") {
		t.Fatalf("expected non-JSON error message, got %v", err)
	}
}

func TestBuildSongDetailParamsNoTrailingComma(t *testing.T) {
	cParam, idsParam := buildSongDetailParams([]int64{101, 202, 303})
	if cParam != `[{"id":101},{"id":202},{"id":303}]` {
		t.Fatalf("unexpected c param: %s", cParam)
	}
	if idsParam != "[101,202,303]" {
		t.Fatalf("unexpected ids param: %s", idsParam)
	}
}

func TestQualityCascadeAndPlayableFormat(t *testing.T) {
	cascade := buildQualityCascade("jymaster")
	expected := []string{"jymaster", "sky", "jyeffect", "hires", "lossless", "exhigh", "higher", "standard"}
	if len(cascade) != len(expected) {
		t.Fatalf("cascade len = %d, want %d (%v)", len(cascade), len(expected), cascade)
	}
	for i := range expected {
		if cascade[i] != expected[i] {
			t.Fatalf("cascade[%d] = %s, want %s", i, cascade[i], expected[i])
		}
	}

	if _, ok := isPlayableAudioType("m4a", "https://cdn.example.com/a.m4a"); ok {
		t.Fatalf("expected m4a to be skipped as non-playable")
	}
	if _, ok := isPlayableAudioType("mp4", "https://cdn.example.com/a.mp4"); ok {
		t.Fatalf("expected mp4 to be skipped as non-playable")
	}
	if ext, ok := isPlayableAudioType("flac", "https://cdn.example.com/a.flac"); !ok || ext != "flac" {
		t.Fatalf("expected flac to be playable, got (%q, %v)", ext, ok)
	}
	if ext, ok := isPlayableAudioType("", "https://cdn.example.com/a.mp3?token=1"); !ok || ext != "mp3" {
		t.Fatalf("expected .mp3 URL to be playable, got (%q, %v)", ext, ok)
	}
}
