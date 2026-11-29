//go:build windows

package win32

import (
	"errors"
	"os"
	"testing"
)

func TestParseWindowsProxyServer(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{name: "empty", raw: "", want: ""},
		{name: "whitespace", raw: "   ", want: ""},
		{name: "host_port", raw: "127.0.0.1:7890", want: "http://127.0.0.1:7890"},
		{name: "http_scheme", raw: "http://127.0.0.1:7890", want: "http://127.0.0.1:7890"},
		{name: "https_scheme", raw: "https://127.0.0.1:7890", want: "https://127.0.0.1:7890"},
		{name: "socks5_scheme", raw: "socks5://127.0.0.1:1080", want: "socks5://127.0.0.1:1080"},
		{name: "socks4_scheme", raw: "socks4://127.0.0.1:1080", want: "socks4://127.0.0.1:1080"},
		{
			name: "multi_proto_prefers_https",
			raw:  "https=127.0.0.1:7890;http=127.0.0.1:7891;socks=127.0.0.1:1080",
			want: "http://127.0.0.1:7890",
		},
		{
			name: "multi_proto_falls_back_to_http",
			raw:  "http=127.0.0.1:7891;socks=127.0.0.1:1080",
			want: "http://127.0.0.1:7891",
		},
		{
			name: "multi_proto_falls_back_to_socks",
			raw:  "socks=127.0.0.1:1080",
			want: "socks5://127.0.0.1:1080",
		},
		{
			name: "unknown_proto_only",
			raw:  "ftp=127.0.0.1:2121",
			want: "",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ParseWindowsProxyServer(tc.raw); got != tc.want {
				t.Fatalf("ParseWindowsProxyServer(%q) = %q, want %q", tc.raw, got, tc.want)
			}
		})
	}
}

func TestOpenURLValidation(t *testing.T) {
	for _, bad := range []string{"", "   ", "file:///C:/Windows/win.ini", "javascript:alert(1)", "ftp://example.com"} {
		if err := OpenURL(bad); !errors.Is(err, os.ErrInvalid) {
			t.Fatalf("OpenURL(%q) err = %v, want os.ErrInvalid", bad, err)
		}
	}
}
