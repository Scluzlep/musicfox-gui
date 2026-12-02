//go:build !android

package ui

func platformHasOverlayPermission() bool { return true }

func platformRequestOverlayPermission() {}
