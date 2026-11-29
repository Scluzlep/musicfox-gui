package pinyin

import (
	"math/bits"
	"strings"
	"unicode"
)

type seg struct {
	full []string
	init []string
}

// FieldIndex holds searchable representations for a single track metadata field.
type FieldIndex struct {
	Raw     string // lowercased, fullwidth-folded original text
	Compact string // lowercased alphanumeric+hanzi without spaces/punctuation
	segs    []seg
}

// TrackIndex indexes the four primary searchable metadata fields of a track.
type TrackIndex struct {
	Fields [4]FieldIndex // Name, Alias, Artist, Album
}

var (
	lingFull = []string{"ling"}
	lingInit = []string{"l"}
)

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
	'靓': {"liang", "jing"},
	'着': {"zhe", "zhuo", "zhao"},
	'了': {"le", "liao"},
	'恶': {"e", "wu"},
	'没': {"mei", "mo"},
	'角': {"jiao", "jue"},
	'强': {"qiang", "jiang"},
	'差': {"cha", "chai", "ci"},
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
	return strings.Fields(foldQuery(rawQuery))
}

// MatchTokens reports whether every token matches at least one field of idx.
func MatchTokens(idx TrackIndex, tokens []string) bool {
	for _, tok := range tokens {
		tok = foldQuery(tok)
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
	if !hasWhitespace(rawQuery) {
		tok := foldQuery(rawQuery)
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
			if matchSegs(f.segs, false, tok) || matchSegs(f.segs, true, tok) {
				return true
			}
		}
	}
	return false
}

func buildFieldIndex(raw string) FieldIndex {
	if raw == "" {
		return FieldIndex{}
	}
	folded := foldQuery(raw)
	var compactBuf strings.Builder
	compactBuf.Grow(len(folded))

	var segs []seg
	var asciiBuf strings.Builder

	flushASCII := func() {
		if asciiBuf.Len() == 0 {
			return
		}
		s := asciiBuf.String()
		asciiBuf.Reset()
		opt := []string{s}
		segs = append(segs, seg{full: opt, init: opt})
	}

	for _, r := range folded {
		if isASCIIAlnum(r) {
			compactBuf.WriteByte(byte(r))
			asciiBuf.WriteByte(byte(r))
			continue
		}
		flushASCII()

		if r == '〇' || (r >= cjkStart && r <= cjkEnd) {
			compactBuf.WriteRune(r)
			fullOpts, initOpts := runePinyin(r)
			if len(fullOpts) > 0 {
				segs = append(segs, seg{full: fullOpts, init: initOpts})
			}
			continue
		}

		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			compactBuf.WriteRune(r)
		}
	}
	flushASCII()

	return FieldIndex{
		Raw:     folded,
		Compact: compactBuf.String(),
		segs:    segs,
	}
}

func runePinyin(r rune) (full []string, initials []string) {
	if r == '〇' {
		return lingFull, lingInit
	}
	var raw []string
	if p, ok := polyphones[r]; ok {
		raw = p
	} else {
		if r < cjkStart || r > cjkEnd {
			return nil, nil
		}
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

func matchSegs(segs []seg, useInit bool, tok string) bool {
	if tok == "" {
		return true
	}
	if len(segs) == 0 {
		return false
	}
	if len(tok) > 64 {
		return matchSegsLong(segs, useInit, tok)
	}

	var active uint64
	for i := range segs {
		opts := segs[i].full
		if useInit {
			opts = segs[i].init
		}
		var nextActive uint64
		for _, opt := range opts {
			if opt == "" {
				continue
			}
			for m := active; m != 0; m &= m - 1 {
				p := bits.TrailingZeros64(m)
				rem := tok[p:]
				if len(opt) >= len(rem) {
					if strings.HasPrefix(opt, rem) {
						return true
					}
				} else if strings.HasPrefix(rem, opt) {
					nextActive |= uint64(1) << (p + len(opt))
				}
			}
			if len(opt) >= len(tok) && strings.Contains(opt, tok) {
				return true
			}
			maxK := len(tok) - 1
			if len(opt) < maxK {
				maxK = len(opt)
			}
			for k := 1; k <= maxK; k++ {
				if opt[len(opt)-k:] == tok[:k] {
					nextActive |= uint64(1) << k
				}
			}
		}
		active = nextActive
	}
	return false
}

func matchSegsLong(segs []seg, useInit bool, tok string) bool {
	active := make([]bool, len(tok))
	nextActive := make([]bool, len(tok))
	for i := range segs {
		opts := segs[i].full
		if useInit {
			opts = segs[i].init
		}
		clear(nextActive)
		for _, opt := range opts {
			if opt == "" {
				continue
			}
			for p := 1; p < len(tok); p++ {
				if !active[p] {
					continue
				}
				rem := tok[p:]
				if len(opt) >= len(rem) {
					if strings.HasPrefix(opt, rem) {
						return true
					}
				} else if strings.HasPrefix(rem, opt) {
					nextActive[p+len(opt)] = true
				}
			}
			if len(opt) >= len(tok) && strings.Contains(opt, tok) {
				return true
			}
			maxK := len(tok) - 1
			if len(opt) < maxK {
				maxK = len(opt)
			}
			for k := 1; k <= maxK; k++ {
				if opt[len(opt)-k:] == tok[:k] {
					nextActive[k] = true
				}
			}
		}
		active, nextActive = nextActive, active
	}
	return false
}

func appendUnique(dst []string, val string) []string {
	for _, existing := range dst {
		if existing == val {
			return dst
		}
	}
	return append(dst, val)
}

func foldQuery(s string) string {
	needsFold := false
	for i := 0; i < len(s); i++ {
		b := s[i]
		if b >= 'A' && b <= 'Z' {
			needsFold = true
			break
		}
		if b >= 0x80 {
			for _, r := range s[i:] {
				if unicode.IsUpper(r) || foldFullwidthASCII(r) != r {
					needsFold = true
					break
				}
			}
			break
		}
	}
	if !needsFold {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		r = unicode.ToLower(r)
		r = foldFullwidthASCII(r)
		b.WriteRune(r)
	}
	return b.String()
}

func hasWhitespace(s string) bool {
	for i := 0; i < len(s); i++ {
		b := s[i]
		if b >= 0x80 {
			for _, r := range s[i:] {
				if unicode.IsSpace(r) {
					return true
				}
			}
			return false
		}
		switch b {
		case ' ', '\t', '\n', '\r', '\v', '\f':
			return true
		}
	}
	return false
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
