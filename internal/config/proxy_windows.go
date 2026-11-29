//go:build windows

package config

import "golang.org/x/sys/windows/registry"

// ResolveSystemProxyURL returns the active Windows Internet Settings proxy when enabled,
// or falls back to the initial startup proxy environment variable.
func ResolveSystemProxyURL() string {
	k, err := registry.OpenKey(
		registry.CURRENT_USER,
		`Software\Microsoft\Windows\CurrentVersion\Internet Settings`,
		registry.QUERY_VALUE,
	)
	if err == nil {
		defer k.Close()
		if enabled, _, err := k.GetIntegerValue("ProxyEnable"); err == nil && enabled == 1 {
			if srv, _, err := k.GetStringValue("ProxyServer"); err == nil {
				if parsed := ParseProxyServer(srv); parsed != "" {
					return parsed
				}
			}
		}
	}
	return InitialProxyURL()
}
