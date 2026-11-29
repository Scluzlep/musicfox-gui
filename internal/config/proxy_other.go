//go:build !windows

package config

// ResolveSystemProxyURL returns the initial startup proxy environment variable on non-Windows hosts.
func ResolveSystemProxyURL() string {
	return InitialProxyURL()
}
