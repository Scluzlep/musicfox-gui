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
			if raw.YTLRC != "" {
				alignLRCByTime(yrc, raw.YTLRC, false)
			} else if raw.TLRC != "" {
				alignTranslationFuzzy(yrc, raw.LRC, raw.TLRC)
			}
			if raw.YRomajiLRC != "" {
				alignLRCByTime(yrc, raw.YRomajiLRC, true)
			} else if raw.RomajiLRC != "" {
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
	sort.Slice(out, func(i, j int) bool {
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
		if rest[i] != '(' {
			i++
			continue
		}
		endMeta := strings.IndexByte(rest[i:], ')')
		if endMeta == -1 {
			break
		}
		meta := rest[i+1 : i+endMeta]
		metaParts := strings.Split(meta, ",")
		if len(metaParts) < 2 {
			i += endMeta + 1
			continue
		}
		wStart, e1 := strconv.ParseInt(strings.TrimSpace(metaParts[0]), 10, 64)
		wDur, e2 := strconv.ParseInt(strings.TrimSpace(metaParts[1]), 10, 64)
		i += endMeta + 1
		wordStart := i
		for i < len(rest) && rest[i] != '(' {
			i++
		}
		wordText := rest[wordStart:i]
		if e1 != nil || e2 != nil || wordText == "" {
			continue
		}
		sb.WriteString(wordText)
		words = append(words, protocol.LyricWord{
			Text:    wordText,
			StartMs: wStart,
			EndMs:   wStart + wDur,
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
	sort.Slice(out, func(i, j int) bool {
		return out[i].StartMs < out[j].StartMs
	})
	fillEndTimes(out)
	return out
}

func parseTimeTag(tag string) (int64, bool) {
	colon := strings.IndexByte(tag, ':')
	if colon <= 0 {
		return 0, false
	}
	minVal, err := strconv.ParseInt(strings.TrimSpace(tag[:colon]), 10, 64)
	if err != nil {
		return 0, false
	}
	secPart := strings.TrimSpace(tag[colon+1:])
	dot := strings.IndexByte(secPart, '.')
	if dot == -1 {
		secVal, err := strconv.ParseInt(secPart, 10, 64)
		if err != nil {
			return 0, false
		}
		return minVal*60000 + secVal*1000, true
	}
	secVal, err := strconv.ParseInt(secPart[:dot], 10, 64)
	if err != nil {
		return 0, false
	}
	frac := secPart[dot+1:]
	if len(frac) > 3 {
		frac = frac[:3]
	}
	msVal, err := strconv.ParseInt(frac, 10, 64)
	if err != nil {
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

func alignLRCByTime(dst []protocol.LyricLine, lrcData string, isRomaji bool) {
	parsed := parseLRC(lrcData)
	if len(parsed) == 0 || len(dst) == 0 {
		return
	}
	byTime := make(map[int64]string, len(parsed))
	for _, p := range parsed {
		if p.Text != "" {
			byTime[p.StartMs] = p.Text
		}
	}
	for i := range dst {
		if txt, ok := byTime[dst[i].StartMs]; ok {
			if isRomaji {
				dst[i].Romaji = txt
			} else {
				dst[i].Translation = txt
			}
			continue
		}
		// Allow small +/-80ms drift between YRC and LRC timestamps.
		for _, p := range parsed {
			diff := p.StartMs - dst[i].StartMs
			if diff >= -80 && diff <= 80 && p.Text != "" {
				if isRomaji {
					dst[i].Romaji = p.Text
				} else {
					dst[i].Translation = p.Text
				}
				break
			}
		}
	}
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
		transByTime[t.StartMs] = t.Text
	}
	for i := range yrc {
		normYRC := strings.TrimSpace(yrc[i].Text)
		if normYRC == "" {
			continue
		}
		for _, o := range orig {
			if o.Text == normYRC {
				if tr, ok := transByTime[o.StartMs]; ok {
					yrc[i].Translation = tr
					break
				}
			}
		}
	}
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
