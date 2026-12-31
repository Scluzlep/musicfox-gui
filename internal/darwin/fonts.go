//go:build darwin && !ios

package darwin

/*
#include <stdlib.h>
#include "darwin_bridge.h"
*/
import "C"

import (
	"encoding/binary"
	"encoding/json"
	"os"
	"sort"
	"strings"
	"unicode/utf16"
	"unsafe"
)

// ListSystemFonts returns sorted unique font family names from CoreText.
func ListSystemFonts() []string {
	cJSON := C.mf_fonts_list_json()
	if cJSON == nil {
		return defaultFallbackFontNames()
	}
	defer C.free(unsafe.Pointer(cJSON))
	var names []string
	if err := json.Unmarshal([]byte(C.GoString(cJSON)), &names); err != nil || len(names) == 0 {
		return defaultFallbackFontNames()
	}
	seen := make(map[string]struct{}, len(names))
	out := make([]string, 0, len(names))
	for _, n := range names {
		clean := strings.TrimSpace(n)
		if clean == "" || strings.HasPrefix(clean, ".") {
			continue
		}
		if _, dup := seen[clean]; dup {
			continue
		}
		seen[clean] = struct{}{}
		out = append(out, clean)
	}
	if len(out) == 0 {
		return defaultFallbackFontNames()
	}
	sort.Strings(out)
	return out
}

func defaultFallbackFontNames() []string {
	return []string{"PingFang SC", "Hiragino Sans GB", "STHeiti", "Songti SC", "SF Pro"}
}

// ResolveFontFilesForWeight resolves a macOS font family name to actual font file paths and TTC face indices.
func ResolveFontFilesForWeight(family string, baseWeight int) (regPath string, regIdx int, boldPath string, boldIdx int, ok bool) {
	fam := strings.TrimSpace(family)
	if fam == "" {
		return "", 0, "", 0, false
	}
	if baseWeight <= 0 {
		baseWeight = 400
	}
	cFam := C.CString(fam)
	defer C.free(unsafe.Pointer(cFam))

	var rPathBuf, bPathBuf [1024]C.char
	var rPSBuf, bPSBuf [256]C.char
	var dummy C.int
	if C.mf_fonts_resolve(
		cFam, C.int(baseWeight),
		&rPathBuf[0], C.int(len(rPathBuf)), &dummy,
		&rPSBuf[0], C.int(len(rPSBuf)),
		&bPathBuf[0], C.int(len(bPathBuf)),
		&bPSBuf[0], C.int(len(bPSBuf)),
	) == 0 {
		return "", 0, "", 0, false
	}
	rp := strings.TrimSpace(C.GoString(&rPathBuf[0]))
	rps := strings.TrimSpace(C.GoString(&rPSBuf[0]))
	if rp == "" {
		return "", 0, "", 0, false
	}
	if _, err := os.Stat(rp); err != nil {
		return "", 0, "", 0, false
	}
	ri := findTTCFaceIndex(rp, rps, fam)

	bp := strings.TrimSpace(C.GoString(&bPathBuf[0]))
	bps := strings.TrimSpace(C.GoString(&bPSBuf[0]))
	bi := ri
	if bp == "" {
		bp = rp
	} else if _, err := os.Stat(bp); err != nil {
		bp = rp
	} else {
		bi = findTTCFaceIndex(bp, bps, fam)
	}
	return rp, ri, bp, bi, true
}

// FindTTCFaceIndex inspects SFNT name tables inside a .ttc file to locate the exact face matching
// postScriptName (nameID 6) or family (nameID 1/16) so SC variants are selected cleanly.
func FindTTCFaceIndex(path, postScriptName, family string) int {
	return findTTCFaceIndex(path, postScriptName, family)
}

// findTTCFaceIndex inspects SFNT name tables inside a .ttc file to locate the exact face matching
// postScriptName (nameID 6) or family (nameID 1/16) so SC variants are selected cleanly.
func findTTCFaceIndex(path, postScriptName, family string) int {
	f, err := os.Open(path)
	if err != nil {
		return 0
	}
	defer f.Close()

	var hdr [12]byte
	if _, err := f.ReadAt(hdr[:], 0); err != nil {
		return 0
	}
	if string(hdr[0:4]) != "ttcf" {
		return 0
	}
	numFonts := binary.BigEndian.Uint32(hdr[8:12])
	if numFonts == 0 || numFonts > 128 {
		return 0
	}
	tbl := make([]byte, int(numFonts)*4)
	if _, err := f.ReadAt(tbl, 12); err != nil {
		return 0
	}

	psLower := strings.ToLower(strings.TrimSpace(postScriptName))
	famLower := strings.ToLower(strings.TrimSpace(family))
	famFallback := -1
	scFallback := -1

	for i := 0; i < int(numFonts); i++ {
		off := int64(binary.BigEndian.Uint32(tbl[i*4:]))
		psNames, famNames := readSFNTNamesAt(f, off)
		for _, p := range psNames {
			if psLower != "" && p == psLower {
				return i
			}
			if scFallback < 0 && (strings.Contains(p, "sc-") || strings.HasSuffix(p, "sc")) {
				scFallback = i
			}
		}
		for _, fn := range famNames {
			if famLower != "" && fn == famLower && famFallback < 0 {
				famFallback = i
			}
		}
	}
	if famFallback >= 0 {
		return famFallback
	}
	if scFallback >= 0 {
		return scFallback
	}
	return 0
}

func readSFNTNamesAt(f *os.File, baseOff int64) (psNames, famNames []string) {
	var sfntHdr [12]byte
	if _, err := f.ReadAt(sfntHdr[:], baseOff); err != nil {
		return nil, nil
	}
	numTables := binary.BigEndian.Uint16(sfntHdr[4:6])
	if numTables == 0 || numTables > 128 {
		return nil, nil
	}
	dirBytes := make([]byte, int(numTables)*16)
	if _, err := f.ReadAt(dirBytes, baseOff+12); err != nil {
		return nil, nil
	}
	var nameOff, nameLen int64
	for i := 0; i < int(numTables); i++ {
		rec := dirBytes[i*16 : i*16+16]
		if string(rec[0:4]) == "name" {
			nameOff = int64(binary.BigEndian.Uint32(rec[8:12]))
			nameLen = int64(binary.BigEndian.Uint32(rec[12:16]))
			break
		}
	}
	if nameOff == 0 || nameLen < 6 {
		return nil, nil
	}
	if nameLen > 64*1024 {
		nameLen = 64 * 1024
	}
	buf := make([]byte, nameLen)
	n, err := f.ReadAt(buf, nameOff)
	if err != nil && n < 6 {
		return nil, nil
	}
	buf = buf[:n]
	count := int(binary.BigEndian.Uint16(buf[2:4]))
	strOff := int(binary.BigEndian.Uint16(buf[4:6]))
	if 6+count*12 > len(buf) || strOff > len(buf) {
		return nil, nil
	}
	for i := 0; i < count; i++ {
		rec := buf[6+i*12 : 6+(i+1)*12]
		platID := binary.BigEndian.Uint16(rec[0:2])
		encID := binary.BigEndian.Uint16(rec[2:4])
		nameID := binary.BigEndian.Uint16(rec[6:8])
		sLen := int(binary.BigEndian.Uint16(rec[8:10]))
		sPos := strOff + int(binary.BigEndian.Uint16(rec[10:12]))
		if (nameID != 1 && nameID != 6 && nameID != 16) || sLen <= 0 || sPos < strOff || sPos+sLen > len(buf) {
			continue
		}
		var s string
		switch platID {
		case 0, 3:
			if sLen >= 2 {
				u16 := make([]uint16, sLen/2)
				for j := range u16 {
					u16[j] = binary.BigEndian.Uint16(buf[sPos+j*2:])
				}
				s = string(utf16.Decode(u16))
			}
		case 1:
			if encID == 0 {
				s = string(buf[sPos : sPos+sLen])
			}
		}
		s = strings.ToLower(strings.TrimSpace(s))
		if s == "" {
			continue
		}
		if nameID == 6 {
			psNames = append(psNames, s)
		} else {
			famNames = append(famNames, s)
		}
	}
	return psNames, famNames
}
