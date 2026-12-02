//go:build windows

package ui

import (
	"os"
	"path/filepath"

	"gioui.org/font"
	"github.com/Scluzlep/musicfox-gui/internal/win32"
)

const platformSysFallbackTail = ", Microsoft YaHei UI, Microsoft YaHei, Segoe UI, Segoe UI Symbol, Segoe UI Emoji, SimSun-ExtB, sans-serif, emoji"

func defaultFontDir() string {
	winDir := os.Getenv("WINDIR")
	if winDir == "" {
		winDir = `C:\Windows`
	}
	return filepath.Join(winDir, "Fonts")
}

func resolveCustomFontFilesForWeight(fam string, baseWeight int) (regPath string, regIdx int, boldPath string, boldIdx int, ok bool) {
	return win32.ResolveFontFilesForWeight(fam, baseWeight)
}

func ensureNeededDefaultFontsLocked(needLight, needReg, needBold bool, nextCache map[string]font.Face) (regFace, boldFace, lightFace font.Face) {
	fontsDir := defaultFontDir()
	regCandidates := []fontCandidate{
		{filepath.Join(fontsDir, "msyh.ttc"), 1},
		{filepath.Join(fontsDir, "msyh.ttc"), 0},
		{filepath.Join(fontsDir, "simhei.ttf"), 0},
		{filepath.Join(fontsDir, "simsun.ttc"), 0},
	}
	boldCandidates := []fontCandidate{
		{filepath.Join(fontsDir, "msyhbd.ttc"), 1},
		{filepath.Join(fontsDir, "msyhbd.ttc"), 0},
	}
	lightCandidates := []fontCandidate{
		{filepath.Join(fontsDir, "msyhl.ttc"), 1},
		{filepath.Join(fontsDir, "msyhl.ttc"), 0},
	}

	if needReg {
		regFace = loadFirstCachedCandidateLocked(regCandidates, nextCache)
	}
	if needBold {
		boldFace = loadFirstCachedCandidateLocked(boldCandidates, nextCache)
		if boldFace == nil {
			if regFace == nil {
				regFace = loadFirstCachedCandidateLocked(regCandidates, nextCache)
			}
			boldFace = regFace
		}
	}
	if needLight {
		lightFace = loadFirstCachedCandidateLocked(lightCandidates, nextCache)
		if lightFace == nil {
			if regFace == nil {
				regFace = loadFirstCachedCandidateLocked(regCandidates, nextCache)
			}
			lightFace = regFace
		}
	}
	return regFace, boldFace, lightFace
}
