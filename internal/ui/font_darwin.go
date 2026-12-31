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
	darwinDefaultFontsOnce sync.Once
	darwinRegCands         []fontCandidate
	darwinBoldCands        []fontCandidate
	darwinLightCands       []fontCandidate
)

func initDarwinDefaultFontCandidates() {
	darwinDefaultFontsOnce.Do(func() {
		add := func(dst *[]fontCandidate, path, ps, fam string) {
			if _, err := os.Stat(path); err == nil {
				*dst = append(*dst, fontCandidate{path: path, idx: darwin.FindTTCFaceIndex(path, ps, fam)})
			}
		}
		// Prefer preinstalled macOS CJK font collections directly via pure-Go SFNT index matching
		// (covers macOS 13..26 including PingFangUI.ttc without invoking CoreText on optional/downloadable families).
		for _, p := range []string{
			"/System/Library/PrivateFrameworks/FontServices.framework/Resources/Reserved/PingFangUI.ttc",
			"/System/Library/PrivateFrameworks/FontServices.framework/Versions/A/Resources/Reserved/PingFangUI.ttc",
			"/System/Library/Fonts/PingFang.ttc",
		} {
			add(&darwinRegCands, p, "PingFangSC-Regular", "PingFang SC")
			add(&darwinBoldCands, p, "PingFangSC-Semibold", "PingFang SC")
			add(&darwinLightCands, p, "PingFangSC-Light", "PingFang SC")
		}
		for _, p := range []string{
			"/System/Library/Fonts/Hiragino Sans GB.ttc",
		} {
			add(&darwinRegCands, p, "HiraginoSansGB-W3", "Hiragino Sans GB")
			add(&darwinBoldCands, p, "HiraginoSansGB-W6", "Hiragino Sans GB")
			add(&darwinLightCands, p, "HiraginoSansGB-W3", "Hiragino Sans GB")
		}
		add(&darwinRegCands, "/System/Library/Fonts/STHeiti Medium.ttc", "STHeitiSC-Medium", "STHeiti")
		add(&darwinBoldCands, "/System/Library/Fonts/STHeiti Medium.ttc", "STHeitiSC-Medium", "STHeiti")
		add(&darwinLightCands, "/System/Library/Fonts/STHeiti Light.ttc", "STHeitiSC-Light", "STHeiti")
		add(&darwinRegCands, "/System/Library/Fonts/Supplemental/Songti.ttc", "STSongti-SC-Regular", "Songti SC")
		add(&darwinBoldCands, "/System/Library/Fonts/Supplemental/Songti.ttc", "STSongti-SC-Bold", "Songti SC")
		add(&darwinLightCands, "/System/Library/Fonts/Supplemental/Songti.ttc", "STSongti-SC-Light", "Songti SC")
		for _, p := range []string{
			"/System/Library/Fonts/Supplemental/Arial Unicode.ttf",
			"/Library/Fonts/Arial Unicode.ttf",
		} {
			if _, err := os.Stat(p); err == nil {
				darwinRegCands = append(darwinRegCands, fontCandidate{path: p, idx: 0})
			}
		}

		if len(darwinRegCands) == 0 {
			for _, fam := range []string{"PingFang SC", "Hiragino Sans GB", "STHeiti"} {
				if rp, ri, bp, bi, ok := darwin.ResolveFontFilesForWeight(fam, 400); ok {
					darwinRegCands = append(darwinRegCands, fontCandidate{path: rp, idx: ri})
					if bp != "" {
						darwinBoldCands = append(darwinBoldCands, fontCandidate{path: bp, idx: bi})
					}
					break
				}
			}
		}
		if home, err := os.UserHomeDir(); err == nil && home != "" && len(darwinRegCands) == 0 {
			matches, _ := filepath.Glob(filepath.Join(home, "Library", "Fonts", "*"))
			for _, m := range matches {
				ext := filepath.Ext(m)
				if ext == ".ttf" || ext == ".ttc" || ext == ".otf" {
					darwinRegCands = append(darwinRegCands, fontCandidate{path: m, idx: 0})
				}
			}
		}
	})
}

func ensureNeededDefaultFontsLocked(needLight, needReg, needBold bool, nextCache map[string]font.Face) (regFace, boldFace, lightFace font.Face) {
	initDarwinDefaultFontCandidates()

	if needReg {
		regFace = loadFirstCachedCandidateLocked(darwinRegCands, nextCache)
	}
	if needBold {
		boldFace = loadFirstCachedCandidateLocked(darwinBoldCands, nextCache)
		if boldFace == nil {
			if regFace == nil {
				regFace = loadFirstCachedCandidateLocked(darwinRegCands, nextCache)
			}
			boldFace = regFace
		}
	}
	if needLight {
		lightFace = loadFirstCachedCandidateLocked(darwinLightCands, nextCache)
		if lightFace == nil {
			if regFace == nil {
				regFace = loadFirstCachedCandidateLocked(darwinRegCands, nextCache)
			}
			lightFace = regFace
		}
	}
	return regFace, boldFace, lightFace
}
