//go:build darwin && !ios

package ui

import (
	"os"
	"path/filepath"
	"sync"

	"gioui.org/font"
	"github.com/Scluzlep/musicfox-gui/internal/darwin"
)

const platformSysFallbackTail = ", PingFang SC, Hiragino Sans GB, STHeiti, Heiti SC, Songti SC, Apple Symbols, Apple Color Emoji, sans-serif, emoji"

func resolveCustomFontFilesForWeight(fam string, baseWeight int) (regPath string, regIdx int, boldPath string, boldIdx int, ok bool) {
	return darwin.ResolveFontFilesForWeight(fam, baseWeight)
}

var (
	darwinStaticFontsOnce sync.Once
	darwinStaticCands     []fontCandidate
)

func darwinFallbackFontCandidates() []fontCandidate {
	darwinStaticFontsOnce.Do(func() {
		paths := []string{
			"/System/Library/Fonts/PingFang.ttc",
			"/System/Library/PrivateFrameworks/FontServices.framework/Versions/A/Resources/Reserved/PingFangUI.ttc",
			"/System/Library/Fonts/Hiragino Sans GB.ttc",
			"/System/Library/Fonts/STHeiti Medium.ttc",
			"/System/Library/Fonts/STHeiti Light.ttc",
			"/System/Library/Fonts/Supplemental/Songti.ttc",
			"/System/Library/Fonts/Supplemental/Arial Unicode.ttf",
			"/Library/Fonts/Arial Unicode.ttf",
		}
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			matches, _ := filepath.Glob(filepath.Join(home, "Library", "Fonts", "*"))
			for _, m := range matches {
				ext := filepath.Ext(m)
				if ext == ".ttf" || ext == ".ttc" || ext == ".otf" {
					paths = append(paths, m)
				}
			}
		}
		var out []fontCandidate
		for _, p := range paths {
			if _, err := os.Stat(p); err == nil {
				out = append(out, fontCandidate{path: p, idx: 0})
			}
		}
		darwinStaticCands = out
	})
	return darwinStaticCands
}

func ensureNeededDefaultFontsLocked(needLight, needReg, needBold bool, nextCache map[string]font.Face) (regFace, boldFace, lightFace font.Face) {
	var regCands, boldCands, lightCands []fontCandidate

	for _, fam := range []string{"PingFang SC", "Hiragino Sans GB", "STHeiti", "Heiti SC", "Songti SC"} {
		if rp, ri, bp, bi, ok := darwin.ResolveFontFilesForWeight(fam, 400); ok {
			regCands = append(regCands, fontCandidate{path: rp, idx: ri})
			if bp != "" {
				boldCands = append(boldCands, fontCandidate{path: bp, idx: bi})
			}
		}
		if needLight {
			if rp, ri, _, _, ok := darwin.ResolveFontFilesForWeight(fam, 300); ok {
				lightCands = append(lightCands, fontCandidate{path: rp, idx: ri})
			}
		}
		if needBold {
			if rp, ri, _, _, ok := darwin.ResolveFontFilesForWeight(fam, 650); ok {
				boldCands = append(boldCands, fontCandidate{path: rp, idx: ri})
			}
		}
	}

	static := darwinFallbackFontCandidates()
	regCands = append(regCands, static...)
	boldCands = append(boldCands, static...)
	lightCands = append(lightCands, static...)

	if needReg {
		regFace = loadFirstCachedCandidateLocked(regCands, nextCache)
	}
	if needBold {
		boldFace = loadFirstCachedCandidateLocked(boldCands, nextCache)
		if boldFace == nil {
			if regFace == nil {
				regFace = loadFirstCachedCandidateLocked(regCands, nextCache)
			}
			boldFace = regFace
		}
	}
	if needLight {
		lightFace = loadFirstCachedCandidateLocked(lightCands, nextCache)
		if lightFace == nil {
			if regFace == nil {
				regFace = loadFirstCachedCandidateLocked(regCands, nextCache)
			}
			lightFace = regFace
		}
	}
	return regFace, boldFace, lightFace
}
