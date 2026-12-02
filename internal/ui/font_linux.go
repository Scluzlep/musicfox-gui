//go:build linux && !android

package ui

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"gioui.org/font"
)

const platformSysFallbackTail = ", Noto Sans CJK SC, Noto Sans SC, Source Han Sans SC, WenQuanYi Micro Hei, Noto Sans, Noto Sans Thai, Noto Sans Arabic, Noto Sans Devanagari, Droid Sans Fallback, DejaVu Sans, FreeSans, sans-serif, emoji"

func fcMatchFont(pattern string) (string, int, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()
	out, err := exec.CommandContext(ctx, "fc-match", "-f", "%{file}\t%{index}\n", pattern).Output()
	if err != nil {
		return "", 0, false
	}
	line := strings.TrimSpace(string(out))
	if line == "" {
		return "", 0, false
	}
	parts := strings.SplitN(line, "\t", 2)
	p := strings.TrimSpace(parts[0])
	if p == "" {
		return "", 0, false
	}
	idx := 0
	if len(parts) == 2 {
		if n, convErr := strconv.Atoi(strings.TrimSpace(parts[1])); convErr == nil && n >= 0 {
			idx = n
		}
	}
	if _, statErr := os.Stat(p); statErr != nil {
		return "", 0, false
	}
	return p, idx, true
}

// ResolveLinuxFontForWeight resolves regular & bold font files for a family name on Linux via fontconfig.
func ResolveLinuxFontForWeight(fam string, baseWeight int) (regPath string, regIdx int, boldPath string, boldIdx int, ok bool) {
	fam = strings.TrimSpace(fam)
	if fam == "" {
		return "", 0, "", 0, false
	}
	fcWeight := "regular"
	if baseWeight < 360 {
		fcWeight = "light"
	} else if baseWeight >= 600 {
		fcWeight = "bold"
	}
	rp, ri, rok := fcMatchFont(fam + ":weight=" + fcWeight)
	if !rok {
		rp, ri, rok = fcMatchFont(fam)
	}
	if !rok {
		return "", 0, "", 0, false
	}
	bp, bi, bok := fcMatchFont(fam + ":weight=bold")
	if !bok {
		bp, bi = rp, ri
	}
	return rp, ri, bp, bi, true
}

// ListLinuxSystemFonts returns sorted unique font families installed on Linux via fc-list.
func ListLinuxSystemFonts() []string {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "fc-list", ":", "family").Output()
	if err != nil {
		return []string{"Noto Sans CJK SC", "WenQuanYi Micro Hei", "DejaVu Sans"}
	}
	seen := make(map[string]struct{})
	for _, rawLine := range strings.Split(string(out), "\n") {
		for _, part := range strings.Split(rawLine, ",") {
			name := strings.TrimSpace(part)
			if name != "" {
				seen[name] = struct{}{}
			}
		}
	}
	if len(seen) == 0 {
		return []string{"Noto Sans CJK SC", "WenQuanYi Micro Hei", "DejaVu Sans"}
	}
	res := make([]string, 0, len(seen))
	for k := range seen {
		res = append(res, k)
	}
	sort.Strings(res)
	return res
}

// PrimaryLinuxCJKFont returns the best available Chinese CJK font file on Linux for overlay rasterization.
func PrimaryLinuxCJKFont(family string, weight int) (string, int, bool) {
	if family != "" && !isDefaultFamilyName(family) {
		if rp, ri, _, _, ok := ResolveLinuxFontForWeight(family, weight); ok {
			return rp, ri, true
		}
	}
	fcWeight := "regular"
	if weight < 360 {
		fcWeight = "light"
	} else if weight >= 600 {
		fcWeight = "bold"
	}
	if p, idx, ok := fcMatchFont(":lang=zh-cn:weight=" + fcWeight); ok {
		return p, idx, true
	}
	if p, idx, ok := fcMatchFont(":lang=zh-cn"); ok {
		return p, idx, true
	}
	for _, cand := range linuxFallbackFontCandidates() {
		if _, err := os.Stat(cand.path); err == nil {
			return cand.path, cand.idx, true
		}
	}
	return "", 0, false
}

var (
	linuxFallbackOnce  sync.Once
	linuxFallbackCands []fontCandidate
)

func linuxFallbackFontCandidates() []fontCandidate {
	linuxFallbackOnce.Do(func() {
		dirs := []string{
			"/usr/share/fonts",
			"/usr/local/share/fonts",
		}
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			dirs = append(dirs, filepath.Join(home, ".local", "share", "fonts"))
		}
		static := []fontCandidate{
			{"/usr/share/fonts/opentype/noto/NotoSansCJK-Regular.ttc", 2},
			{"/usr/share/fonts/opentype/noto/NotoSansCJK-Regular.ttc", 0},
			{"/usr/share/fonts/noto-cjk/NotoSansCJK-Regular.ttc", 2},
			{"/usr/share/fonts/noto-cjk/NotoSansCJK-Regular.ttc", 0},
			{"/usr/share/fonts/truetype/wqy/wqy-microhei.ttc", 0},
			{"/usr/share/fonts/truetype/wqy/wqy-zenhei.ttc", 0},
			{"/usr/share/fonts/truetype/noto/NotoSansSC-Regular.ttf", 0},
			{"/usr/share/fonts/truetype/droid/DroidSansFallbackFull.ttf", 0},
		}
		var out []fontCandidate
		out = append(out, static...)
		for _, root := range dirs {
			_ = filepath.WalkDir(root, func(p string, d os.DirEntry, walkErr error) error {
				if walkErr != nil || d == nil || d.IsDir() {
					return nil
				}
				lower := strings.ToLower(d.Name())
				if (strings.HasSuffix(lower, ".ttc") || strings.HasSuffix(lower, ".ttf") || strings.HasSuffix(lower, ".otf")) &&
					(strings.Contains(lower, "notosanscjk") || strings.Contains(lower, "notosanssc") ||
						strings.Contains(lower, "sourcehansans") || strings.Contains(lower, "wqy") ||
						strings.Contains(lower, "droidsansfallback")) {
					out = append(out, fontCandidate{path: p, idx: 0})
				}
				return nil
			})
		}
		linuxFallbackCands = out
	})
	return linuxFallbackCands
}

func resolveCustomFontFilesForWeight(fam string, baseWeight int) (regPath string, regIdx int, boldPath string, boldIdx int, ok bool) {
	return ResolveLinuxFontForWeight(fam, baseWeight)
}

func ensureNeededDefaultFontsLocked(needLight, needReg, needBold bool, nextCache map[string]font.Face) (regFace, boldFace, lightFace font.Face) {
	var regCands, boldCands, lightCands []fontCandidate
	if p, idx, ok := fcMatchFont(":lang=zh-cn:weight=regular"); ok {
		regCands = append(regCands, fontCandidate{p, idx})
	}
	if p, idx, ok := fcMatchFont(":lang=zh-cn:weight=bold"); ok {
		boldCands = append(boldCands, fontCandidate{p, idx})
	}
	if p, idx, ok := fcMatchFont(":lang=zh-cn:weight=light"); ok {
		lightCands = append(lightCands, fontCandidate{p, idx})
	}

	if needReg {
		regFace = loadFirstCachedCandidateLocked(regCands, nextCache)
		if regFace == nil {
			regFace = loadFirstCachedCandidateLocked(linuxFallbackFontCandidates(), nextCache)
		}
	}
	if needBold {
		boldFace = loadFirstCachedCandidateLocked(boldCands, nextCache)
		if boldFace == nil {
			boldFace = loadFirstCachedCandidateLocked(linuxFallbackFontCandidates(), nextCache)
		}
		if boldFace == nil {
			if regFace == nil {
				regFace = loadFirstCachedCandidateLocked(regCands, nextCache)
				if regFace == nil {
					regFace = loadFirstCachedCandidateLocked(linuxFallbackFontCandidates(), nextCache)
				}
			}
			boldFace = regFace
		}
	}
	if needLight {
		lightFace = loadFirstCachedCandidateLocked(lightCands, nextCache)
		if lightFace == nil {
			lightFace = loadFirstCachedCandidateLocked(linuxFallbackFontCandidates(), nextCache)
		}
		if lightFace == nil {
			if regFace == nil {
				regFace = loadFirstCachedCandidateLocked(regCands, nextCache)
				if regFace == nil {
					regFace = loadFirstCachedCandidateLocked(linuxFallbackFontCandidates(), nextCache)
				}
			}
			lightFace = regFace
		}
	}
	return regFace, boldFace, lightFace
}
