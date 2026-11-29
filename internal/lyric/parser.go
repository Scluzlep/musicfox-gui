package lyric

import (
	"encoding/json"
	"sort"
	"strconv"
	"strings"

	"github.com/Scluzlep/musicfox-gui/internal/protocol"
)

type RawLyricPayload struct {
	YRC        string
	YTLRC      string
	YRomajiLRC string
	LRC        string
	TLRC       string
	RomajiLRC  string
}

func ParseAll(raw RawLyricPayload) []protocol.LyricLine {
	if strings.TrimSpace(raw.YRC) != "" {
		if yrc := parseYRC(raw.YRC); len(yrc) > 0 {
			alignedTrans := false
			if raw.YTLRC != "" {
				alignedTrans = alignLRCByTime(yrc, raw.YTLRC, false)
			}
			if !alignedTrans && raw.TLRC != "" {
				alignTranslationFuzzy(yrc, raw.LRC, raw.TLRC)
			}
			alignedRomaji := false
			if raw.YRomajiLRC != "" {
				alignedRomaji = alignLRCByTime(yrc, raw.YRomajiLRC, true)
			}
			if !alignedRomaji && raw.RomajiLRC != "" {
				alignLRCByTime(yrc, raw.RomajiLRC, true)
			}
			return yrc
		}
	}

	lines := parseLRC(raw.LRC)
	if len(lines) == 0 {
		return nil
	}
	if raw.TLRC != "" {
		alignLRCByTime(lines, raw.TLRC, false)
	}
	if raw.RomajiLRC != "" {
		alignLRCByTime(lines, raw.RomajiLRC, true)
	}
	return lines
}

func parseYRC(data string) []protocol.LyricLine {
	rawLines := strings.Split(data, "\n")
	out := make([]protocol.LyricLine, 0, len(rawLines))
	for _, raw := range rawLines {
		line := strings.TrimSpace(strings.TrimPrefix(raw, "\ufeff"))
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "{") {
			if parsed := parseJSONYRCLine(line); parsed != nil {
				out = append(out, *parsed)
			}
			continue
		}
		if strings.HasPrefix(line, "[") {
			if parsed := parseBracketYRCLine(line); parsed != nil {
				out = append(out, *parsed)
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		return out[i].StartMs < out[j].StartMs
	})
	fillEndTimes(out)
	return out
}

func parseJSONYRCLine(line string) *protocol.LyricLine {
	var payload struct {
		T int64 `json:"t"`
		C []struct {
			Tx string  `json:"tx"`
			Tr []int64 `json:"tr"`
		} `json:"c"`
	}
	if err := json.Unmarshal([]byte(line), &payload); err != nil || len(payload.C) == 0 {
		return nil
	}
	var sb strings.Builder
	words := make([]protocol.LyricWord, 0, len(payload.C))
	cur := payload.T
	for _, c := range payload.C {
		if c.Tx == "" {
			continue
		}
		sb.WriteString(c.Tx)
		wStart := cur
		wEnd := cur + 300
		if len(c.Tr) >= 2 {
			wStart = payload.T + c.Tr[0]
			wEnd = wStart + c.Tr[1]
		}
		cur = wEnd
		words = append(words, protocol.LyricWord{
			Text:    c.Tx,
			StartMs: wStart,
			EndMs:   wEnd,
		})
	}
	txt := strings.TrimSpace(sb.String())
	if txt == "" {
		return nil
	}
	end := payload.T + 2500
	if len(words) > 0 {
		end = words[len(words)-1].EndMs
	}
	return &protocol.LyricLine{
		StartMs: payload.T,
		EndMs:   end,
		Text:    txt,
		Words:   words,
	}
}

func parseBracketYRCLine(line string) *protocol.LyricLine {
	closeIdx := strings.IndexByte(line, ']')
	if closeIdx <= 1 {
		return nil
	}
	parts := strings.Split(line[1:closeIdx], ",")
	if len(parts) < 2 {
		return nil
	}
	startMs, err1 := strconv.ParseInt(strings.TrimSpace(parts[0]), 10, 64)
	durMs, err2 := strconv.ParseInt(strings.TrimSpace(parts[1]), 10, 64)
	if err1 != nil || err2 != nil {
		return nil
	}
	rest := line[closeIdx+1:]
	words := make([]protocol.LyricWord, 0, 16)
	var sb strings.Builder

	i := 0
	for i < len(rest) {
		start, dur, consumed, ok := parseYRCWordMeta(rest[i:])
		if !ok {
			i++
			continue
		}
		i += consumed
		wordStart := i
		for i < len(rest) {
			if rest[i] == '(' {
				if _, _, _, isNextMeta := parseYRCWordMeta(rest[i:]); isNextMeta {
					break
				}
			}
			i++
		}
		wordText := rest[wordStart:i]
		if wordText == "" {
			continue
		}
		sb.WriteString(wordText)
		words = append(words, protocol.LyricWord{
			Text:    wordText,
			StartMs: start,
			EndMs:   start + dur,
		})
	}
	if len(words) == 0 {
		plain := strings.TrimSpace(rest)
		if plain == "" {
			return nil
		}
		return &protocol.LyricLine{
			StartMs: startMs,
			EndMs:   startMs + durMs,
			Text:    plain,
		}
	}
	return &protocol.LyricLine{
		StartMs: startMs,
		EndMs:   startMs + durMs,
		Text:    sb.String(),
		Words:   words,
	}
}

func parseYRCWordMeta(s string) (startMs, durMs int64, consumed int, ok bool) {
	if len(s) < 5 || s[0] != '(' {
		return 0, 0, 0, false
	}
	endMeta := strings.IndexByte(s, ')')
	if endMeta <= 1 {
		return 0, 0, 0, false
	}
	meta := s[1:endMeta]
	parts := strings.Split(meta, ",")
	if len(parts) < 2 {
		return 0, 0, 0, false
	}
	for _, p := range parts {
		trimmed := strings.TrimSpace(p)
		if trimmed == "" {
			return 0, 0, 0, false
		}
		for j := 0; j < len(trimmed); j++ {
			if trimmed[j] < '0' || trimmed[j] > '9' {
				return 0, 0, 0, false
			}
		}
	}
	wStart, err1 := strconv.ParseInt(strings.TrimSpace(parts[0]), 10, 64)
	wDur, err2 := strconv.ParseInt(strings.TrimSpace(parts[1]), 10, 64)
	if err1 != nil || err2 != nil {
		return 0, 0, 0, false
	}
	return wStart, wDur, endMeta + 1, true
}

func parseLRC(data string) []protocol.LyricLine {
	if strings.TrimSpace(data) == "" {
		return nil
	}
	rawLines := strings.Split(data, "\n")
	out := make([]protocol.LyricLine, 0, len(rawLines))
	for _, raw := range rawLines {
		line := strings.TrimSpace(strings.TrimPrefix(raw, "\ufeff"))
		if line == "" || !strings.HasPrefix(line, "[") {
			continue
		}
		var times []int64
		rest := line
		for strings.HasPrefix(rest, "[") {
			closeIdx := strings.IndexByte(rest, ']')
			if closeIdx == -1 {
				break
			}
			tag := rest[1:closeIdx]
			if ms, ok := parseTimeTag(tag); ok {
				times = append(times, ms)
			}
			rest = rest[closeIdx+1:]
		}
		text := strings.TrimSpace(rest)
		if len(times) == 0 || text == "" {
			continue
		}
		for _, t := range times {
			out = append(out, protocol.LyricLine{
				StartMs: t,
				Text:    text,
			})
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		return out[i].StartMs < out[j].StartMs
	})
	merged := make([]protocol.LyricLine, 0, len(out))
	for _, item := range out {
		if n := len(merged); n > 0 && merged[n-1].StartMs == item.StartMs && merged[n-1].Translation == "" {
			merged[n-1].Translation = item.Text
			continue
		}
		merged = append(merged, item)
	}
	fillEndTimes(merged)
	return merged
}

func isASCIIDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func parseTimeTag(tag string) (int64, bool) {
	colon := strings.IndexByte(tag, ':')
	if colon <= 0 {
		return 0, false
	}
	minStr := strings.TrimSpace(tag[:colon])
	if !isASCIIDigits(minStr) {
		return 0, false
	}
	minVal, err := strconv.ParseInt(minStr, 10, 64)
	if err != nil || minVal < 0 {
		return 0, false
	}
	secPart := strings.TrimSpace(tag[colon+1:])
	sep := strings.IndexAny(secPart, ".:")
	if sep == -1 {
		if !isASCIIDigits(secPart) {
			return 0, false
		}
		secVal, err := strconv.ParseInt(secPart, 10, 64)
		if err != nil || secVal < 0 {
			return 0, false
		}
		return minVal*60000 + secVal*1000, true
	}
	secStr := secPart[:sep]
	frac := secPart[sep+1:]
	if !isASCIIDigits(secStr) || !isASCIIDigits(frac) {
		return 0, false
	}
	secVal, err := strconv.ParseInt(secStr, 10, 64)
	if err != nil || secVal < 0 {
		return 0, false
	}
	if len(frac) > 3 {
		frac = frac[:3]
	}
	msVal, err := strconv.ParseInt(frac, 10, 64)
	if err != nil || msVal < 0 {
		return 0, false
	}
	switch len(frac) {
	case 1:
		msVal *= 100
	case 2:
		msVal *= 10
	}
	return minVal*60000 + secVal*1000 + msVal, true
}

func fillEndTimes(lines []protocol.LyricLine) {
	for i := range lines {
		if lines[i].EndMs <= lines[i].StartMs {
			if i+1 < len(lines) {
				lines[i].EndMs = lines[i+1].StartMs
			} else {
				lines[i].EndMs = lines[i].StartMs + 5000
			}
		}
	}
}

func alignLRCByTime(dst []protocol.LyricLine, lrcData string, isRomaji bool) bool {
	parsed := parseLRC(lrcData)
	if len(parsed) == 0 || len(dst) == 0 {
		return false
	}
	byTime := make(map[int64]string, len(parsed))
	for _, p := range parsed {
		if p.Text != "" {
			if _, exists := byTime[p.StartMs]; !exists {
				byTime[p.StartMs] = p.Text
			}
		}
	}
	matched := 0
	for i := range dst {
		if txt, ok := findNearestLineText(dst[i].StartMs, byTime, parsed, 80); ok {
			if isRomaji {
				dst[i].Romaji = txt
			} else {
				dst[i].Translation = txt
			}
			matched++
		}
	}
	return len(parsed) > 0 && matched > 0
}

func alignTranslationFuzzy(yrc []protocol.LyricLine, origLRC, transLRC string) {
	orig := parseLRC(origLRC)
	trans := parseLRC(transLRC)
	if len(orig) == 0 || len(trans) == 0 {
		alignLRCByTime(yrc, transLRC, false)
		return
	}
	transByTime := make(map[int64]string, len(trans))
	for _, t := range trans {
		if t.Text != "" {
			transByTime[t.StartMs] = t.Text
		}
	}
	type alignedOrig struct {
		startMs int64
		text    string
		trans   string
	}
	origPairs := make([]alignedOrig, 0, len(orig))
	for _, o := range orig {
		normOrig := strings.TrimSpace(o.Text)
		if normOrig == "" {
			continue
		}
		if tr, ok := findNearestLineText(o.StartMs, transByTime, trans, 80); ok {
			origPairs = append(origPairs, alignedOrig{
				startMs: o.StartMs,
				text:    normOrig,
				trans:   tr,
			})
		}
	}
	for i := range yrc {
		normYRC := strings.TrimSpace(yrc[i].Text)
		if normYRC == "" {
			continue
		}
		bestDiff := int64(1<<62 - 1)
		bestTrans := ""
		for _, pair := range origPairs {
			if pair.text != normYRC {
				continue
			}
			diff := pair.startMs - yrc[i].StartMs
			if diff < 0 {
				diff = -diff
			}
			if diff < bestDiff {
				bestDiff = diff
				bestTrans = pair.trans
			}
		}
		if bestTrans != "" {
			yrc[i].Translation = bestTrans
			continue
		}
		if tr, ok := findNearestLineText(yrc[i].StartMs, transByTime, trans, 80); ok {
			yrc[i].Translation = tr
		}
	}
}

func findNearestLineText(targetMs int64, exactMap map[int64]string, lines []protocol.LyricLine, maxDriftMs int64) (string, bool) {
	if txt, ok := exactMap[targetMs]; ok && txt != "" {
		return txt, true
	}
	bestDiff := maxDriftMs + 1
	bestText := ""
	for _, l := range lines {
		if l.Text == "" {
			continue
		}
		diff := l.StartMs - targetMs
		if diff < 0 {
			diff = -diff
		}
		if diff <= maxDriftMs && diff < bestDiff {
			bestDiff = diff
			bestText = l.Text
		}
	}
	return bestText, bestText != ""
}

// ComputeProgress returns active line index and line sweep progress in [0, 1].
func ComputeProgress(lines []protocol.LyricLine, posMs int64) (activeIdx int, sweepRatio float64) {
	if len(lines) == 0 {
		return -1, 0
	}
	activeIdx = -1
	for i := len(lines) - 1; i >= 0; i-- {
		if posMs >= lines[i].StartMs {
			activeIdx = i
			break
		}
	}
	if activeIdx < 0 {
		return -1, 0
	}
	line := lines[activeIdx]
	if len(line.Words) > 0 {
		totalRunes := 0
		for _, w := range line.Words {
			totalRunes += len([]rune(w.Text))
		}
		if totalRunes <= 0 {
			totalRunes = 1
		}
		completedRunes := 0.0
		for _, w := range line.Words {
			rCount := float64(len([]rune(w.Text)))
			if posMs < w.StartMs {
				break
			}
			if w.EndMs <= w.StartMs || posMs >= w.EndMs {
				completedRunes += rCount
				continue
			}
			frac := float64(posMs-w.StartMs) / float64(w.EndMs-w.StartMs)
			completedRunes += rCount * frac
			break
		}
		ratio := completedRunes / float64(totalRunes)
		if ratio < 0 {
			ratio = 0
		} else if ratio > 1 {
			ratio = 1
		}
		return activeIdx, ratio
	}

	dur := line.EndMs - line.StartMs
	if dur <= 0 {
		return activeIdx, 1
	}
	ratio := float64(posMs-line.StartMs) / float64(dur)
	if ratio < 0 {
		ratio = 0
	} else if ratio > 1 {
		ratio = 1
	}
	return activeIdx, ratio
}
