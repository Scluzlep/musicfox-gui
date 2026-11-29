package lyric

import (
	"testing"

	"github.com/Scluzlep/musicfox-gui/internal/protocol"
)

func TestParseTimeTagColonMillisAndRejectNegative(t *testing.T) {
	valid := []struct {
		tag  string
		want int64
	}{
		{"00:00.00", 0},
		{"01:02.34", 62340},
		{"01:02:34", 62340},
		{"01:02:3", 62300},
		{"01:02:345", 62345},
		{"01:02:3456", 62345},
		{"02:05", 125000},
	}
	for _, tc := range valid {
		got, ok := parseTimeTag(tc.tag)
		if !ok || got != tc.want {
			t.Fatalf("parseTimeTag(%q) = (%d, %v), want (%d, true)", tc.tag, got, ok, tc.want)
		}
	}

	invalid := []string{
		"-01:02.00",
		"-00:02.00",
		"01:-02.00",
		"01:-00.50",
		"01:02.-05",
		"01:02:-05",
		"01:-02",
		"01:02.",
		"01:02:",
		"01:02:03:04",
		"ar:Artist",
		"offset:500",
	}
	for _, tag := range invalid {
		if got, ok := parseTimeTag(tag); ok {
			t.Fatalf("parseTimeTag(%q) unexpectedly succeeded with %d", tag, got)
		}
	}
}

func TestParseLRCMergeConsecutiveIdenticalTimestampsAndSortStable(t *testing.T) {
	lrc := "[00:10.00]Original Line 1\n" +
		"[00:10.00]Translation Line 1\n" +
		"[00:20:50][00:30.00]Chorus\n" +
		"[00:20:50]副歌1\n" +
		"[00:30.00]副歌2\n" +
		"[-00:05.00]Should be ignored\n"

	lines := parseLRC(lrc)
	if len(lines) != 3 {
		t.Fatalf("expected 3 merged lines, got %d: %+v", len(lines), lines)
	}
	if lines[0].StartMs != 10000 || lines[0].EndMs != 20500 || lines[0].Text != "Original Line 1" || lines[0].Translation != "Translation Line 1" {
		t.Fatalf("unexpected line[0]: %+v", lines[0])
	}
	if lines[1].StartMs != 20500 || lines[1].EndMs != 30000 || lines[1].Text != "Chorus" || lines[1].Translation != "副歌1" {
		t.Fatalf("unexpected line[1]: %+v", lines[1])
	}
	if lines[2].StartMs != 30000 || lines[2].EndMs != 35000 || lines[2].Text != "Chorus" || lines[2].Translation != "副歌2" {
		t.Fatalf("unexpected line[2]: %+v", lines[2])
	}

	// Third identical timestamp does not overwrite already-populated .Translation.
	three := parseLRC("[00:05.00]A\n[00:05.00]B\n[00:05.00]C\n")
	if len(three) != 2 || three[0].Text != "A" || three[0].Translation != "B" || three[1].Text != "C" || three[1].Translation != "" {
		t.Fatalf("unexpected 3-line identical-timestamp result: %+v", three)
	}
}

func TestAlignLRCByTimeReturnAndParseAllFallbacks(t *testing.T) {
	dst := []protocol.LyricLine{{StartMs: 10000, Text: "Hello"}}
	if alignLRCByTime(dst, "[00:00.00]\n", false) {
		t.Fatalf("expected false for empty parsed lines")
	}
	if alignLRCByTime(dst, "[05:00.00]Far Away\n", false) {
		t.Fatalf("expected false when matched == 0")
	}
	if !alignLRCByTime(dst, "[00:10.05]你好\n", false) || dst[0].Translation != "你好" {
		t.Fatalf("expected true and aligned translation, got %+v", dst[0])
	}

	// When YTLRC and YRomajiLRC fail to align (empty or unmatched timestamps),
	// ParseAll falls back cleanly to TLRC and RomajiLRC.
	raw := RawLyricPayload{
		YRC:        "[10000,2000](10000,1000,0)君(11000,1000,0)よ\n",
		YTLRC:      "[09:00.00]Unmatched YTLRC\n",
		YRomajiLRC: "[00:00.00]\n",
		LRC:        "[00:10.00]君よ\n",
		TLRC:       "[00:10.00]亲爱的你\n",
		RomajiLRC:  "[00:10.00]kimi yo\n",
	}
	lines := ParseAll(raw)
	if len(lines) != 1 {
		t.Fatalf("expected 1 line, got %d", len(lines))
	}
	if lines[0].Translation != "亲爱的你" {
		t.Fatalf("expected fallback TLRC translation '亲爱的你', got %q", lines[0].Translation)
	}
	if lines[0].Romaji != "kimi yo" {
		t.Fatalf("expected fallback RomajiLRC 'kimi yo', got %q", lines[0].Romaji)
	}
}

func TestParseAllLRCOnlyAndComputeProgress(t *testing.T) {
	lines := ParseAll(RawLyricPayload{
		LRC:       "[00:01:00]Line One\n[00:03.00]Line Two\n",
		TLRC:      "[00:01.00]第一行\n",
		RomajiLRC: "[00:03:00]line two romaji\n",
	})
	if len(lines) != 2 {
		t.Fatalf("expected 2 lines, got %d", len(lines))
	}
	if lines[0].Translation != "第一行" || lines[1].Romaji != "line two romaji" {
		t.Fatalf("unexpected LRC alignments: %+v", lines)
	}
	idx, ratio := ComputeProgress(lines, 2000)
	if idx != 0 || ratio != 0.5 {
		t.Fatalf("ComputeProgress(2000) = (%d, %v), want (0, 0.5)", idx, ratio)
	}
}
