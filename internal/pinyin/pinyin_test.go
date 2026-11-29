package pinyin

import (
	"fmt"
	"strings"
	"testing"
)

func TestBasicTrackMatching(t *testing.T) {
	idx := BuildTrackIndex("基诺山", "", "曹方", "黑色香水")

	shouldMatch := []string{
		"hsxs",
		"cf",
		"jns",
		"hsxs cf",
		"jns cf hsxs",
		"heisexiangshui",
		"caofang",
		"jinuoshan",
		"基诺",
		"黑色香水",
		"HSXS CF",
	}
	for _, q := range shouldMatch {
		if !MatchQuery(idx, q) {
			t.Errorf("MatchQuery(%q) = false, want true", q)
		}
	}

	shouldNotMatch := []string{
		"zhoujielun",
		"xyz",
		"jns xyz",
	}
	for _, q := range shouldNotMatch {
		if MatchQuery(idx, q) {
			t.Errorf("MatchQuery(%q) = true, want false", q)
		}
	}
}

func TestAliasMatching(t *testing.T) {
	idx := BuildTrackIndex("偷心", "电视剧《繁花》插曲", "张学友", "偷心")

	for _, q := range []string{"fh", "fanhua", "插曲", "繁花插曲", "dsj fh", "zxy fh"} {
		if !MatchQuery(idx, q) {
			t.Errorf("MatchQuery(%q) = false, want true", q)
		}
	}
	if MatchQuery(idx, "fh xyz") {
		t.Errorf("MatchQuery(%q) = true, want false", "fh xyz")
	}
}

func TestPolyphonesAndUmlaut(t *testing.T) {
	cases := []struct {
		text    string
		queries []string
	}{
		{"重庆", []string{"cq", "zq", "chongqing", "zhongqing"}},
		{"银行", []string{"yh", "yx", "yinhang", "yinxing"}},
		{"旅行", []string{"lx", "lh", "lvxing", "luxing"}},
		{"快乐", []string{"kl", "ky", "kuaile", "kuaiyue"}},
		{"音乐", []string{"yy", "yl", "yinyue", "yinle"}},
		{"长大", []string{"zd", "cd", "zhangda", "changda"}},
		{"长城", []string{"cc", "zc", "changcheng", "zhangcheng"}},
		{"朴树", []string{"ps", "pushu", "piaoshu"}},
		{"单依纯", []string{"syc", "dyc", "shanyichun", "danyichun"}},
		{"绿色", []string{"l", "ls", "lv", "lu", "lvse", "luse"}},
		{"女儿情", []string{"neq", "n", "nv", "nu", "nverqing", "nuerqing"}},
		{"频率", []string{"pl", "pinlv", "pinlu"}},
		{"率真", []string{"lz", "sz", "lvzhen", "luzhen", "shuaizhen"}},
		{"阿婆", []string{"ap", "ep", "apo", "epo"}},
		{"曾轶可", []string{"cyk", "zyk", "cengyike", "zengyike"}},
		{"成都", []string{"cd", "chengdou", "chengdu"}},
		{"二零〇八", []string{"ellb", "erlinglingba", "ling", "〇"}},
		{"靓女", []string{"ln", "jn", "liangnv", "liangnu", "jingnv", "jingnu"}},
		{"着急", []string{"zj", "zheji", "zhuoji", "zhaoji"}},
		{"了解", []string{"lj", "lejie", "liaojie", "lexie", "liaoxie"}},
		{"可恶", []string{"ke", "kw", "kee", "kewu"}},
		{"沉没", []string{"cm", "chenmei", "chenmo"}},
		{"主角", []string{"zj", "zhujiao", "zhujue"}},
		{"倔强", []string{"jq", "jj", "jueqiang", "juejiang"}},
		{"参差", []string{"cc", "cancha", "canchai", "canci"}},
		{"出差", []string{"cc", "chucha", "chuchai", "chuci"}},
	}

	for _, tc := range cases {
		idx := BuildTrackIndex(tc.text, "", "", "")
		for _, q := range tc.queries {
			if !MatchQuery(idx, q) {
				t.Errorf("%q failed to match %q (segs=%+v)", tc.text, q, idx.Fields[0].segs)
			}
		}
	}
}

func TestMixedHanziASCIIAndPunctuation(t *testing.T) {
	idx := BuildTrackIndex("告白气球 (KTV版)", "Love你", "G.E.M.邓紫棋", "第1季-Live")

	for _, q := range []string{
		"ktv",
		"ktvb",
		"ktvban",
		"gbqq ktvb",
		"loveni",
		"loven",
		"gem",
		"g.e.m.",
		"gemdzq",
		"d1j",
		"di1ji",
		"d1jlive",
	} {
		if !MatchQuery(idx, q) {
			t.Errorf("MatchQuery(%q) = false, want true", q)
		}
	}
}

func TestManyPolyphonesMidSyllableAndFullwidth(t *testing.T) {
	// 12 polyphones in one string: previously truncated by maxVariants=8.
	many := BuildTrackIndex("重长行乐朝调藏弹传还降觉", "", "", "")
	for _, q := range []string{
		// All-primary initials and full
		"ccxyzdctchjj",
		"chongchangxingyuezhaodiaocangtanchuanhaijiangjue",
		// All-secondary initials and full (2^12 combinations without truncation)
		"zzhlctzdzhxj",
		"zhongzhanghanglechaotiaozangdanzhuanhuanxiangjiao",
		// Mixed primary/secondary across >3 polyphones
		"czhlcdzdchxj",
		"chongzhanghanglechaodiao",
		// Mid-syllable substring spanning multiple polyphones: ch[ong]+[zhang]+[ha]ng
		"ongzhangha",
		"ongch",
	} {
		if !MatchQuery(many, q) {
			t.Errorf("many-polyphone failed to match %q", q)
		}
	}

	// Single-char substring inside multi-char pinyin syllable.
	green := BuildTrackIndex("绿色", "", "", "")
	for _, q := range []string{"v", "u", "e", "l", "s"} {
		if !MatchQuery(green, q) {
			t.Errorf("single-char substring %q should match 绿色", q)
		}
	}
	if MatchQuery(green, "z") {
		t.Errorf("single-char %q should not match 绿色", "z")
	}

	// Long (>64 byte) token fallback path.
	longText := strings.Repeat("重长行乐", 5) // 20 chars
	longIdx := BuildTrackIndex(longText, "", "", "")
	longFull := strings.Repeat("zhongzhanghangle", 5) // 80 bytes > 64
	if !MatchQuery(longIdx, longFull) {
		t.Fatalf("long >64-byte query failed to match")
	}
	if MatchQuery(longIdx, longFull+"x") {
		t.Fatalf("long >64-byte non-matching query unexpectedly matched")
	}

	// Fullwidth ASCII on queries and fullwidth whitespace.
	idx := BuildTrackIndex("告白气球 (KTV版)", "", "G.E.M.邓紫棋", "第１季")
	for _, q := range []string{"ＫＴＶＢ", "ＧＥＭ", "ｄ１ｊ", "ＫＴＶ　ＧＥＭ"} {
		if !MatchQuery(idx, q) {
			t.Errorf("fullwidth query %q failed to match", q)
		}
	}
	if !MatchTokens(idx, []string{"ＫＴＶＢＡＮ"}) {
		t.Errorf("MatchTokens failed on fullwidth token")
	}
}

func TestTableCoverageAndBounds(t *testing.T) {
	if len(pinyinTable) != 20902 {
		t.Fatalf("pinyinTable len = %d, want 20902", len(pinyinTable))
	}
	// Spot-check start and end of CJK Unified Ideographs block.
	if s := syllables[pinyinTable['一'-cjkStart]]; s != "yi" {
		t.Fatalf("一 -> %q, want yi", s)
	}
	if s := syllables[pinyinTable['龥'-cjkStart]]; s == "" {
		t.Fatalf("龥 (U+9FA5) unexpectedly unmapped")
	}
	// U+3007 ('〇') must map cleanly outside cjkStart..cjkEnd without panic.
	full, init := runePinyin('〇')
	if len(full) != 1 || full[0] != "ling" || len(init) != 1 || init[0] != "l" {
		t.Fatalf("runePinyin('〇') = (%v, %v), want ([ling], [l])", full, init)
	}
}

func TestMatchAllocationFree(t *testing.T) {
	idx := BuildTrackIndex("重长行乐朝调藏弹传还降觉", "告白气球 (KTV版)", "G.E.M.邓紫棋", "黑色香水")
	tokens := ParseQueryTokens("zzhlctzdzhxj hsxs")
	allocs := testing.AllocsPerRun(100, func() {
		if !MatchTokens(idx, tokens) {
			t.Fatal("expected match")
		}
	})
	if allocs != 0 {
		t.Fatalf("MatchTokens allocated %.1f times, want 0", allocs)
	}

	allocsQuery := testing.AllocsPerRun(100, func() {
		if !MatchQuery(idx, "ongzhangha") {
			t.Fatal("expected match")
		}
	})
	if allocsQuery != 0 {
		t.Fatalf("MatchQuery allocated %.1f times, want 0", allocsQuery)
	}
}

func BenchmarkMatch2000Tracks(b *testing.B) {
	samples := [][4]string{
		{"基诺山", "", "曹方", "黑色香水"},
		{"晴天", "七里香电影插曲", "周杰伦", "叶惠美"},
		{"单依纯", "好声音", "朴树", "生如夏花"},
		{"绿色 (Live)", "抖音热歌", "陈雪凝", "绿色"},
		{"成都", "", "赵雷", "无法长大"},
		{"G.E.M.邓紫棋", "KTV版", "光年之外", "新的心跳"},
		{"重庆森林", "电影原声", "王菲", "胡思乱想"},
		{"Love Story", "", "Taylor Swift", "Fearless"},
	}

	tracks := make([]TrackIndex, 2000)
	for i := range tracks {
		s := samples[i%len(samples)]
		tracks[i] = BuildTrackIndex(fmt.Sprintf("%s %d", s[0], i), s[1], s[2], s[3])
	}

	queries := [][]string{
		ParseQueryTokens("hsxs cf"),
		ParseQueryTokens("zjl"),
		ParseQueryTokens("lvse"),
		ParseQueryTokens("ktvb gem"),
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		tokens := queries[i%len(queries)]
		hits := 0
		for j := range tracks {
			if MatchTokens(tracks[j], tokens) {
				hits++
			}
		}
		if hits == 0 {
			b.Fatalf("expected non-zero hits for %v", tokens)
		}
	}
}
