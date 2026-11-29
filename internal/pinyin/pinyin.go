package pinyin

import (
	"strings"
	"unicode"
)

const maxVariants = 8

// FieldIndex holds searchable representations for a single track metadata field.
type FieldIndex struct {
	Raw      string   // lowercased original text
	Compact  string   // lowercased alphanumeric+hanzi without spaces/punctuation
	Full     []string // contiguous full-pinyin strings (bounded polyphone combinations, e.g. up to 8)
	Initials []string // contiguous initial-letter strings (bounded polyphone combinations, e.g. up to 8)
}

// TrackIndex indexes the four primary searchable metadata fields of a track.
type TrackIndex struct {
	Fields [4]FieldIndex // Name, Alias, Artist, Album
}

// polyphones overrides or expands table readings for common music/name polyphones.
var polyphones = map[rune][]string{
	'重': {"chong", "zhong"},
	'长': {"chang", "zhang"},
	'行': {"xing", "hang"},
	'乐': {"yue", "le"},
	'朝': {"zhao", "chao"},
	'调': {"diao", "tiao"},
	'藏': {"cang", "zang"},
	'弹': {"tan", "dan"},
	'传': {"chuan", "zhuan"},
	'还': {"hai", "huan"},
	'降': {"jiang", "xiang"},
	'觉': {"jue", "jiao"},
	'柏': {"bo", "bai"},
	'朴': {"piao", "pu"},
	'单': {"shan", "dan"},
	'阿': {"a", "e"},
	'奇': {"qi", "ji"},
	'茜': {"qian", "xi"},
	'厦': {"xia", "sha"},
	'叶': {"ye", "xie"},
	'曾': {"ceng", "zeng"},
	'解': {"jie", "xie"},
	'宿': {"su", "xiu"},
	'盛': {"sheng", "cheng"},
	'给': {"gei", "ji"},
	'血': {"xue", "xie"},
	'露': {"lu", "lou"},
	'模': {"mo", "mu"},
	'便': {"bian", "pian"},
	'系': {"xi", "ji"},
	'率': {"lv", "shuai"},
	'佛': {"fo", "fu"},
	'塞': {"sai", "se"},
	'乾': {"qian", "gan"},
	'都': {"dou", "du"},
	'为': {"wei"},
	'曲': {"qu"},
	'少': {"shao"},
}

// BuildTrackIndex constructs a TrackIndex for a track's name, alias, artist, and album.
func BuildTrackIndex(name, alias, artist, album string) TrackIndex {
	return TrackIndex{
		Fields: [4]FieldIndex{
			buildFieldIndex(name),
			buildFieldIndex(alias),
			buildFieldIndex(artist),
			buildFieldIndex(album),
		},
	}
}

// ParseQueryTokens splits a raw search query into normalized lowercase tokens.
func ParseQueryTokens(rawQuery string) []string {
	if rawQuery == "" {
		return nil
	}
	return strings.Fields(strings.ToLower(rawQuery))
}

// MatchTokens reports whether every token matches at least one field of idx.
func MatchTokens(idx TrackIndex, tokens []string) bool {
	for _, tok := range tokens {
		if tok == "" {
			continue
		}
		if !matchTrackToken(idx, tok, isASCII(tok)) {
			return false
		}
	}
	return true
}

// MatchQuery parses rawQuery and matches all tokens against idx.
func MatchQuery(idx TrackIndex, rawQuery string) bool {
	if rawQuery == "" {
		return true
	}
	if !strings.ContainsAny(rawQuery, " \t\n\r\v\f") {
		tok := strings.ToLower(rawQuery)
		return matchTrackToken(idx, tok, isASCII(tok))
	}
	return MatchTokens(idx, ParseQueryTokens(rawQuery))
}

func matchTrackToken(idx TrackIndex, tok string, ascii bool) bool {
	for i := range idx.Fields {
		f := &idx.Fields[i]
		if f.Raw == "" {
			continue
		}
		if strings.Contains(f.Raw, tok) {
			return true
		}
		if f.Compact != f.Raw && strings.Contains(f.Compact, tok) {
			return true
		}
		if ascii {
			for _, full := range f.Full {
				if strings.Contains(full, tok) {
					return true
				}
			}
			for _, init := range f.Initials {
				if strings.Contains(init, tok) {
					return true
				}
			}
		}
	}
	return false
}

func buildFieldIndex(raw string) FieldIndex {
	if raw == "" {
		return FieldIndex{}
	}
	lower := strings.ToLower(raw)
	var compactBuf strings.Builder
	compactBuf.Grow(len(lower))

	type seg struct {
		full []string
		init []string
	}
	var segs []seg
	var asciiBuf strings.Builder
	hasBranch := false

	flushASCII := func() {
		if asciiBuf.Len() == 0 {
			return
		}
		s := asciiBuf.String()
		asciiBuf.Reset()
		opt := []string{s}
		segs = append(segs, seg{full: opt, init: opt})
	}

	for _, r := range lower {
		r = foldFullwidthASCII(r)
		if isASCIIAlnum(r) {
			compactBuf.WriteByte(byte(r))
			asciiBuf.WriteByte(byte(r))
			continue
		}
		flushASCII()

		if r >= cjkStart && r <= cjkEnd {
			compactBuf.WriteRune(r)
			fullOpts, initOpts := runePinyin(r)
			if len(fullOpts) > 0 {
				if len(fullOpts) > 1 || len(initOpts) > 1 {
					hasBranch = true
				}
				segs = append(segs, seg{full: fullOpts, init: initOpts})
			}
			continue
		}

		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			compactBuf.WriteRune(r)
		}
	}
	flushASCII()

	fi := FieldIndex{
		Raw:     lower,
		Compact: compactBuf.String(),
	}
	if len(segs) == 0 {
		return fi
	}

	if !hasBranch {
		var fullB, initB strings.Builder
		for _, s := range segs {
			fullB.WriteString(s.full[0])
			initB.WriteString(s.init[0])
		}
		fi.Full = []string{fullB.String()}
		fi.Initials = []string{initB.String()}
		return fi
	}

	fullVariants := []string{""}
	initVariants := []string{""}
	for _, s := range segs {
		fullVariants = expandVariants(fullVariants, s.full, maxVariants)
		initVariants = expandVariants(initVariants, s.init, maxVariants)
	}
	fi.Full = fullVariants
	fi.Initials = initVariants
	return fi
}

func runePinyin(r rune) (full []string, initials []string) {
	var raw []string
	if p, ok := polyphones[r]; ok {
		raw = p
	} else {
		idx := pinyinTable[r-cjkStart]
		if idx == 0 {
			return nil, nil
		}
		raw = []string{syllables[idx]}
	}

	full = make([]string, 0, len(raw)*2)
	initials = make([]string, 0, len(raw))
	for _, s := range raw {
		if s == "" {
			continue
		}
		full = appendUnique(full, s)
		initials = appendUnique(initials, s[:1])
		// Keep ü normalized cleanly: e.g. lv/lu, nv/nu, lve/lue, nve/nue.
		if strings.ContainsRune(s, 'v') {
			full = appendUnique(full, strings.ReplaceAll(s, "v", "u"))
		}
	}
	return full, initials
}

func expandVariants(cur []string, opts []string, limit int) []string {
	if len(opts) == 0 {
		return cur
	}
	if len(opts) == 1 {
		suffix := opts[0]
		for i := range cur {
			cur[i] += suffix
		}
		return cur
	}

	next := make([]string, 0, min(len(cur)*len(opts), limit))
	// Emit primary option first across existing variants so primary reading is never dropped under cap.
	for _, opt := range opts {
		for _, prefix := range cur {
			next = appendUnique(next, prefix+opt)
			if len(next) >= limit {
				return next
			}
		}
	}
	return next
}

func appendUnique(dst []string, val string) []string {
	for _, existing := range dst {
		if existing == val {
			return dst
		}
	}
	return append(dst, val)
}

func foldFullwidthASCII(r rune) rune {
	switch {
	case r >= '０' && r <= '９':
		return '0' + (r - '０')
	case r >= 'Ａ' && r <= 'Ｚ':
		return 'a' + (r - 'Ａ')
	case r >= 'ａ' && r <= 'ｚ':
		return 'a' + (r - 'ａ')
	default:
		return r
	}
}

func isASCIIAlnum(r rune) bool {
	return (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9')
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}
