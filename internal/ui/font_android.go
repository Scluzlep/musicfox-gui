//go:build android

package ui

import (
	"encoding/xml"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"gioui.org/font"
)

const platformSysFallbackTail = ", Noto Sans CJK SC, Noto Sans SC, Noto Sans, Noto Sans Thai, Noto Sans Arabic, Noto Sans Devanagari, Droid Sans Fallback, Roboto, sans-serif, emoji"

type androidFontEntry struct {
	weight int
	index  int
	path   string
}

func parseAndroidZHFontsXML() []androidFontEntry {
	xmlPaths := []string{"/system/etc/fonts.xml", "/vendor/etc/fonts.xml"}
	var out []androidFontEntry
	type xmlFont struct {
		Weight string `xml:"weight,attr"`
		Index  string `xml:"index,attr"`
		Name   string `xml:",chardata"`
	}
	type xmlFamily struct {
		Lang  string    `xml:"lang,attr"`
		Fonts []xmlFont `xml:"font"`
	}
	type xmlFamilies struct {
		Families []xmlFamily `xml:"family"`
	}
	fontDirs := []string{"/system/fonts", "/product/fonts", "/system_ext/fonts"}
	for _, xp := range xmlPaths {
		raw, err := os.ReadFile(xp)
		if err != nil {
			continue
		}
		var doc xmlFamilies
		if err := xml.Unmarshal(raw, &doc); err != nil {
			continue
		}
		for _, fam := range doc.Families {
			if !strings.Contains(strings.ToLower(fam.Lang), "zh-hans") && !strings.Contains(strings.ToLower(fam.Lang), "zh-cn") {
				continue
			}
			for _, f := range fam.Fonts {
				name := strings.TrimSpace(f.Name)
				if name == "" {
					continue
				}
				w, _ := strconv.Atoi(strings.TrimSpace(f.Weight))
				if w <= 0 {
					w = 400
				}
				idx, _ := strconv.Atoi(strings.TrimSpace(f.Index))
				if idx < 0 {
					idx = 0
				}
				for _, dir := range fontDirs {
					full := filepath.Join(dir, name)
					if _, err := os.Stat(full); err == nil {
						out = append(out, androidFontEntry{weight: w, index: idx, path: full})
						break
					}
				}
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		return out[i].weight < out[j].weight
	})
	return out
}

func androidDefaultFontCandidates() (regCands, boldCands, lightCands []fontCandidate) {
	entries := parseAndroidZHFontsXML()
	for _, e := range entries {
		c := fontCandidate{path: e.path, idx: e.index}
		switch {
		case e.weight <= 350:
			lightCands = append(lightCands, c)
		case e.weight >= 600:
			boldCands = append(boldCands, c)
		default:
			regCands = append(regCands, c)
		}
	}
	fallbacks := []fontCandidate{
		{"/system/fonts/NotoSansCJK-Regular.ttc", 2},
		{"/system/fonts/NotoSansCJK-Regular.ttc", 0},
		{"/system/fonts/NotoSansSC-Regular.otf", 0},
		{"/system/fonts/NotoSansSC-Regular.ttf", 0},
		{"/system/fonts/DroidSansFallback.ttf", 0},
		{"/system/fonts/Roboto-Regular.ttf", 0},
	}
	regCands = append(regCands, fallbacks...)
	boldCands = append(boldCands,
		fontCandidate{"/system/fonts/NotoSansCJK-Bold.ttc", 2},
		fontCandidate{"/system/fonts/NotoSansCJK-Bold.ttc", 0},
		fontCandidate{"/system/fonts/NotoSansCJK-Medium.ttc", 2},
		fontCandidate{"/system/fonts/NotoSansCJK-Regular.ttc", 2},
	)
	boldCands = append(boldCands, fallbacks...)
	lightCands = append(lightCands,
		fontCandidate{"/system/fonts/NotoSansCJK-Light.ttc", 2},
		fontCandidate{"/system/fonts/NotoSansCJK-Regular.ttc", 2},
	)
	lightCands = append(lightCands, fallbacks...)
	return regCands, boldCands, lightCands
}

func resolveCustomFontFilesForWeight(fam string, baseWeight int) (regPath string, regIdx int, boldPath string, boldIdx int, ok bool) {
	clean := strings.TrimSpace(fam)
	if clean == "" {
		return "", 0, "", 0, false
	}
	// If user passed an explicit font file path or Android /system/fonts entry, try resolving it directly.
	if info, err := os.Stat(clean); err == nil && !info.IsDir() {
		return clean, 0, clean, 0, true
	}
	return "", 0, "", 0, false
}

func ensureNeededDefaultFontsLocked(needLight, needReg, needBold bool, nextCache map[string]font.Face) (regFace, boldFace, lightFace font.Face) {
	regCands, boldCands, lightCands := androidDefaultFontCandidates()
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
