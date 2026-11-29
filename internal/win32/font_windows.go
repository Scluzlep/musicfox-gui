//go:build windows

package win32

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"unicode/utf16"

	"golang.org/x/sys/windows/registry"
)

type fontFaceEntry struct {
	path      string
	faceIdx   int
	families  []string
	fullNames []string
	weight    uint16
	isBold    bool
	isItalic  bool
	isRegular bool
}

type regFontItem struct {
	valNameLower string
	path         string
}

var (
	fontIndexOnce sync.Once
	fontIndexList []fontFaceEntry
)

var fontQueryAliases = map[string][]string{
	"微软雅黑": {"microsoft yahei"},
	"雅黑":   {"microsoft yahei"},
	"等线":   {"dengxian"},
	"黑体":   {"simhei"},
	"宋体":   {"simsun"},
	"新宋体":  {"nsimsun"},
	"楷体":   {"kaiti", "stkaiti"},
	"仿宋":   {"fangsong", "stfangsong"},
	"幼圆":   {"youyuan"},
	"华文细黑": {"stxihei"},
	"华文黑体": {"stheitisc", "stsong", "stxihei"},
	"华文楷体": {"stkaiti"},
	"华文宋体": {"stsong"},
	"华文仿宋": {"stfangsong"},
	"霞鹜文楷": {"lxgw"},
	"思源黑体": {"source han sans", "noto sans sc", "noto sans cjk"},
	"思源宋体": {"source han serif", "noto serif sc", "noto serif cjk"},
	"苹方":   {"pingfang"},
}

// ResolveFontFiles resolves an installed Windows font family name (English or localized CJK)
// to its regular and optional bold OpenType/TrueType file paths and TTC face indices without
// loading full font payloads into the Go heap.
func ResolveFontFiles(family string) (regularPath string, regularFaceIdx int, boldPath string, boldFaceIdx int, ok bool) {
	return ResolveFontFilesForWeight(family, 400)
}

// ResolveFontFilesForWeight resolves the base face closest to baseWeight and the paired bold face
// closest to targetBold (>= 650/700) without loading full font payloads into memory.
func ResolveFontFilesForWeight(family string, baseWeight int) (basePath string, baseFaceIdx int, boldPath string, boldFaceIdx int, ok bool) {
	query := strings.ToLower(strings.TrimSpace(family))
	if query == "" {
		return "", 0, "", 0, false
	}
	if baseWeight <= 0 {
		baseWeight = 400
	}

	// Fast path: match candidate files via Windows font registry value names/filenames first
	// so common fonts resolve in a few milliseconds without scanning every font in %WINDIR%\Fonts.
	if candidates := matchRegistryFontCandidates(query); len(candidates) > 0 {
		fastEntries := make([]fontFaceEntry, 0, len(candidates)*2)
		for _, p := range candidates {
			fastEntries = append(fastEntries, parseFontFileMetadata(p)...)
		}
		if rp, ri, bp, bi, found := selectBestFontPairForWeight(fastEntries, query, baseWeight); found {
			return rp, ri, bp, bi, true
		}
	}

	fontIndexOnce.Do(func() {
		fontIndexList = buildSystemFontIndex()
	})
	return selectBestFontPairForWeight(fontIndexList, query, baseWeight)
}

func selectBestFontPairForWeight(entries []fontFaceEntry, query string, baseWeight int) (basePath string, baseFaceIdx int, boldPath string, boldFaceIdx int, ok bool) {
	baseScore := -1
	boldScore := -1
	var baseEntry, boldEntry fontFaceEntry

	targetBold := 700
	if baseWeight >= 650 {
		targetBold = 900
	} else if baseWeight <= 350 {
		targetBold = 600
	}

	for _, entry := range entries {
		if entry.isItalic {
			continue
		}
		matchTier := matchFontQuery(entry, query)
		if matchTier == 0 {
			continue
		}

		bScore := matchTier*10000 - absInt(int(entry.weight)-baseWeight)*5
		if baseWeight == 400 && entry.isRegular && !entry.isBold {
			bScore += 200
		}
		if bScore > baseScore {
			baseScore = bScore
			baseEntry = entry
		}

		bldScore := matchTier*10000 - absInt(int(entry.weight)-targetBold)*5
		if entry.weight >= 600 || entry.isBold {
			bldScore += 300
		}
		if bldScore > boldScore {
			boldScore = bldScore
			boldEntry = entry
		}
	}

	if baseScore < 0 {
		return "", 0, "", 0, false
	}

	if boldScore >= 0 {
		return baseEntry.path, baseEntry.faceIdx, boldEntry.path, boldEntry.faceIdx, true
	}
	return baseEntry.path, baseEntry.faceIdx, "", 0, true
}

func matchRegistryFontCandidates(query string) []string {
	terms := []string{query}
	for zh, alts := range fontQueryAliases {
		if strings.Contains(query, zh) {
			terms = append(terms, alts...)
		}
	}
	// Strip common style suffixes for candidate matching (e.g. "Microsoft YaHei UI" -> "microsoft yahei").
	if fields := strings.Fields(query); len(fields) >= 2 {
		terms = append(terms, strings.Join(fields[:2], " "))
	}

	items := collectRegistryFontItems()
	seen := make(map[string]struct{})
	var out []string
	for _, it := range items {
		fileLower := strings.ToLower(filepath.Base(it.path))
		matched := false
		for _, term := range terms {
			if term == "" {
				continue
			}
			if strings.Contains(it.valNameLower, term) || strings.Contains(fileLower, strings.ReplaceAll(term, " ", "")) {
				matched = true
				break
			}
		}
		if !matched {
			continue
		}
		key := strings.ToLower(it.path)
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, it.path)
	}
	return out
}

func matchFontQuery(entry fontFaceEntry, query string) int {
	for _, fam := range entry.families {
		if fam == query {
			return 3
		}
	}
	for _, full := range entry.fullNames {
		if full == query {
			return 2
		}
	}
	return 0
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

func buildSystemFontIndex() []fontFaceEntry {
	paths := collectSystemFontPaths()
	entries := make([]fontFaceEntry, 0, len(paths)*2)
	for _, p := range paths {
		parsed := parseFontFileMetadata(p)
		entries = append(entries, parsed...)
	}
	return entries
}

func fontDirs() (sysFontsDir, localFontsDir string) {
	winDir := os.Getenv("WINDIR")
	if winDir == "" {
		winDir = `C:\Windows`
	}
	sysFontsDir = filepath.Join(winDir, "Fonts")
	if localApp := os.Getenv("LOCALAPPDATA"); localApp != "" {
		localFontsDir = filepath.Join(localApp, "Microsoft", "Windows", "Fonts")
	}
	return sysFontsDir, localFontsDir
}

func resolveFontPathCandidate(raw, sysFontsDir, localFontsDir string) (string, bool) {
	p := strings.TrimSpace(raw)
	if p == "" {
		return "", false
	}
	if !filepath.IsAbs(p) {
		cand := filepath.Join(sysFontsDir, p)
		if _, err := os.Stat(cand); err == nil {
			p = cand
		} else if localFontsDir != "" {
			cand2 := filepath.Join(localFontsDir, p)
			if _, err := os.Stat(cand2); err == nil {
				p = cand2
			} else {
				return "", false
			}
		} else {
			return "", false
		}
	}
	ext := strings.ToLower(filepath.Ext(p))
	if ext != ".ttf" && ext != ".ttc" && ext != ".otf" {
		return "", false
	}
	return filepath.Clean(p), true
}

func collectRegistryFontItems() []regFontItem {
	sysFontsDir, localFontsDir := fontDirs()
	var items []regFontItem

	const regFontPath = `SOFTWARE\Microsoft\Windows NT\CurrentVersion\Fonts`
	for _, root := range []registry.Key{registry.LOCAL_MACHINE, registry.CURRENT_USER} {
		k, err := registry.OpenKey(root, regFontPath, registry.QUERY_VALUE)
		if err != nil {
			continue
		}
		names, err := k.ReadValueNames(0)
		if err == nil {
			for _, name := range names {
				val, valType, err := k.GetStringValue(name)
				if err != nil {
					continue
				}
				if valType == registry.EXPAND_SZ {
					if expanded, expErr := registry.ExpandString(val); expErr == nil {
						val = expanded
					}
				}
				if p, ok := resolveFontPathCandidate(val, sysFontsDir, localFontsDir); ok {
					items = append(items, regFontItem{
						valNameLower: strings.ToLower(name),
						path:         p,
					})
				}
			}
		}
		_ = k.Close()
	}
	return items
}

func collectSystemFontPaths() []string {
	sysFontsDir, localFontsDir := fontDirs()

	seen := make(map[string]struct{})
	var out []string
	addPath := func(clean string) {
		key := strings.ToLower(clean)
		if _, exists := seen[key]; exists {
			return
		}
		seen[key] = struct{}{}
		out = append(out, clean)
	}

	for _, it := range collectRegistryFontItems() {
		addPath(it.path)
	}

	for _, dir := range []string{localFontsDir, sysFontsDir} {
		if dir == "" {
			continue
		}
		des, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, de := range des {
			if de.IsDir() {
				continue
			}
			ext := strings.ToLower(filepath.Ext(de.Name()))
			if ext != ".ttf" && ext != ".ttc" && ext != ".otf" {
				continue
			}
			addPath(filepath.Clean(filepath.Join(dir, de.Name())))
		}
	}

	return out
}

func parseFontFileMetadata(path string) []fontFaceEntry {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()

	var hdr [12]byte
	if _, err := f.ReadAt(hdr[:], 0); err != nil {
		return nil
	}

	var faceOffsets []int64
	tag := string(hdr[0:4])
	if tag == "ttcf" {
		numFonts := binary.BigEndian.Uint32(hdr[8:12])
		if numFonts == 0 || numFonts > 64 {
			return nil
		}
		tableBuf := make([]byte, int(numFonts)*4)
		if _, err := f.ReadAt(tableBuf, 12); err != nil {
			return nil
		}
		faceOffsets = make([]int64, numFonts)
		for i := range faceOffsets {
			faceOffsets[i] = int64(binary.BigEndian.Uint32(tableBuf[i*4:]))
		}
	} else if (hdr[0] == 0x00 && hdr[1] == 0x01 && hdr[2] == 0x00 && hdr[3] == 0x00) ||
		tag == "OTTO" || tag == "true" || tag == "typ1" {
		faceOffsets = []int64{0}
	} else {
		return nil
	}

	entries := make([]fontFaceEntry, 0, len(faceOffsets))
	for faceIdx, off := range faceOffsets {
		if entry, ok := parseSingleSFNTMetadata(f, path, faceIdx, off); ok {
			entries = append(entries, entry)
		}
	}
	return entries
}

func parseSingleSFNTMetadata(f *os.File, path string, faceIdx int, baseOff int64) (fontFaceEntry, bool) {
	var sfntHdr [12]byte
	if _, err := f.ReadAt(sfntHdr[:], baseOff); err != nil {
		return fontFaceEntry{}, false
	}
	numTables := binary.BigEndian.Uint16(sfntHdr[4:6])
	if numTables == 0 || numTables > 128 {
		return fontFaceEntry{}, false
	}

	dirBytes := make([]byte, int(numTables)*16)
	if _, err := f.ReadAt(dirBytes, baseOff+12); err != nil {
		return fontFaceEntry{}, false
	}

	var nameOff, nameLen int64
	var os2Off, os2Len int64
	var headOff, headLen int64
	for i := 0; i < int(numTables); i++ {
		rec := dirBytes[i*16 : i*16+16]
		tag := string(rec[0:4])
		tOff := int64(binary.BigEndian.Uint32(rec[8:12]))
		tLen := int64(binary.BigEndian.Uint32(rec[12:16]))
		switch tag {
		case "name":
			nameOff, nameLen = tOff, tLen
		case "OS/2":
			os2Off, os2Len = tOff, tLen
		case "head":
			headOff, headLen = tOff, tLen
		}
	}
	if nameOff == 0 || nameLen < 6 {
		return fontFaceEntry{}, false
	}

	var weight uint16 = 400
	var isBold, isItalic bool
	if os2Off > 0 && os2Len >= 6 {
		if os2Len > 64 {
			os2Len = 64
		}
		readLen := int(os2Len)
		buf := make([]byte, readLen)
		if _, err := f.ReadAt(buf, os2Off); err == nil {
			weight = binary.BigEndian.Uint16(buf[4:6])
			if weight >= 600 {
				isBold = true
			}
			if readLen >= 64 {
				fsSel := binary.BigEndian.Uint16(buf[62:64])
				if fsSel&0x20 != 0 {
					isBold = true
				}
				if fsSel&0x01 != 0 {
					isItalic = true
				}
			}
		}
	}
	if headOff > 0 && headLen >= 46 {
		var macStyleBuf [2]byte
		if _, err := f.ReadAt(macStyleBuf[:], headOff+44); err == nil {
			macStyle := binary.BigEndian.Uint16(macStyleBuf[:])
			if macStyle&0x01 != 0 {
				isBold = true
			}
			if macStyle&0x02 != 0 {
				isItalic = true
			}
		}
	}

	if nameLen > 64*1024 {
		nameLen = 64 * 1024
	}
	nameBuf := make([]byte, nameLen)
	nRead, err := f.ReadAt(nameBuf, nameOff)
	if err != nil && nRead < 6 {
		return fontFaceEntry{}, false
	}
	nameBuf = nameBuf[:nRead]

	count := int(binary.BigEndian.Uint16(nameBuf[2:4]))
	strOff := int(binary.BigEndian.Uint16(nameBuf[4:6]))
	if 6+count*12 > len(nameBuf) || strOff > len(nameBuf) {
		return fontFaceEntry{}, false
	}

	famSet := make(map[string]struct{})
	fullSet := make(map[string]struct{})
	var subNames []string

	for i := 0; i < count; i++ {
		rec := nameBuf[6+i*12 : 6+(i+1)*12]
		platformID := binary.BigEndian.Uint16(rec[0:2])
		encodingID := binary.BigEndian.Uint16(rec[2:4])
		nameID := binary.BigEndian.Uint16(rec[6:8])
		sLen := int(binary.BigEndian.Uint16(rec[8:10]))
		sPos := strOff + int(binary.BigEndian.Uint16(rec[10:12]))

		if nameID != 1 && nameID != 2 && nameID != 4 && nameID != 16 && nameID != 17 {
			continue
		}
		if sLen <= 0 || sPos < strOff || sPos+sLen > len(nameBuf) {
			continue
		}
		decoded := decodeSFNTNameString(platformID, encodingID, nameBuf[sPos:sPos+sLen])
		decoded = strings.ToLower(strings.TrimSpace(decoded))
		if decoded == "" {
			continue
		}
		switch nameID {
		case 1, 16:
			famSet[decoded] = struct{}{}
		case 4:
			fullSet[decoded] = struct{}{}
		case 2, 17:
			subNames = append(subNames, decoded)
		}
	}

	if len(famSet) == 0 && len(fullSet) == 0 {
		return fontFaceEntry{}, false
	}

	isRegular := false
	for _, sub := range subNames {
		if strings.Contains(sub, "italic") || strings.Contains(sub, "oblique") {
			isItalic = true
		}
		if strings.Contains(sub, "bold") && !strings.Contains(sub, "semibold") && !strings.Contains(sub, "demibold") {
			isBold = true
		}
		if sub == "regular" || sub == "normal" || sub == "book" || sub == "常规" || sub == "标准" {
			isRegular = true
		}
	}
	if isBold {
		isRegular = false
	}

	families := make([]string, 0, len(famSet))
	for k := range famSet {
		families = append(families, k)
	}
	fullNames := make([]string, 0, len(fullSet))
	for k := range fullSet {
		fullNames = append(fullNames, k)
	}

	return fontFaceEntry{
		path:      path,
		faceIdx:   faceIdx,
		families:  families,
		fullNames: fullNames,
		weight:    weight,
		isBold:    isBold,
		isItalic:  isItalic,
		isRegular: isRegular,
	}, true
}

func decodeSFNTNameString(platformID, encodingID uint16, raw []byte) string {
	switch platformID {
	case 3, 0:
		if len(raw) < 2 {
			return ""
		}
		u16 := make([]uint16, len(raw)/2)
		for i := range u16 {
			u16[i] = binary.BigEndian.Uint16(raw[i*2:])
		}
		return string(utf16.Decode(u16))
	case 1:
		if encodingID == 0 {
			for _, b := range raw {
				if b >= 0x80 || b == 0 {
					return ""
				}
			}
			return string(raw)
		}
	}
	return ""
}
