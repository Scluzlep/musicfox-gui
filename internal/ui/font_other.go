//go:build !windows && !linux && !android && (!darwin || ios)

package ui

import "gioui.org/font"

const platformSysFallbackTail = ", sans-serif, emoji"

func resolveCustomFontFilesForWeight(_ string, _ int) (string, int, string, int, bool) {
	return "", 0, "", 0, false
}

func ensureNeededDefaultFontsLocked(_, _, _ bool, _ map[string]font.Face) (font.Face, font.Face, font.Face) {
	return nil, nil, nil
}
