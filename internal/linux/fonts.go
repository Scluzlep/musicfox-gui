//go:build linux && !android

package linux

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Scluzlep/musicfox-gui/internal/overlaydraw"
	"golang.org/x/image/font/sfnt"
)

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

func isDefaultFamily(fam string) bool {
	fam = strings.TrimSpace(fam)
	return fam == "" || strings.EqualFold(fam, "Microsoft YaHei UI") || strings.EqualFold(fam, "默认") || strings.EqualFold(fam, "Barlow")
}

func ListSystemFonts() []string {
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

func ResolveOverlayFonts(family string, weight int) (reg, bold *sfnt.Font) {
	if !isDefaultFamily(family) {
		fcW := "regular"
		if weight >= 600 {
			fcW = "bold"
		}
		if p, idx, ok := fcMatchFont(strings.TrimSpace(family) + ":weight=" + fcW); ok {
			reg = overlaydraw.LoadFontSFNT(p, idx)
		}
		if bp, bidx, ok := fcMatchFont(strings.TrimSpace(family) + ":weight=bold"); ok {
			bold = overlaydraw.LoadFontSFNT(bp, bidx)
		}
	}
	if reg == nil {
		for _, pat := range []string{":lang=zh-cn:weight=regular", ":lang=zh-cn"} {
			if p, idx, ok := fcMatchFont(pat); ok {
				reg = overlaydraw.LoadFontSFNT(p, idx)
				if reg != nil {
					break
				}
			}
		}
	}
	if bold == nil {
		if bp, bidx, ok := fcMatchFont(":lang=zh-cn:weight=bold"); ok {
			bold = overlaydraw.LoadFontSFNT(bp, bidx)
		}
	}
	if reg == nil {
		cands := []struct {
			path string
			idx  int
		}{
			{"/usr/share/fonts/opentype/noto/NotoSansCJK-Regular.ttc", 2},
			{"/usr/share/fonts/opentype/noto/NotoSansCJK-Regular.ttc", 0},
			{"/usr/share/fonts/noto-cjk/NotoSansCJK-Regular.ttc", 2},
			{"/usr/share/fonts/truetype/wqy/wqy-microhei.ttc", 0},
			{"/usr/share/fonts/truetype/wqy/wqy-zenhei.ttc", 0},
		}
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			cands = append(cands, struct {
				path string
				idx  int
			}{filepath.Join(home, ".local/share/fonts/NotoSansCJK-Regular.ttc"), 0})
		}
		for _, cand := range cands {
			if f := overlaydraw.LoadFontSFNT(cand.path, cand.idx); f != nil {
				reg = f
				break
			}
		}
	}
	if bold == nil {
		bold = reg
	}
	if reg == nil {
		reg = bold
	}
	return reg, bold
}
