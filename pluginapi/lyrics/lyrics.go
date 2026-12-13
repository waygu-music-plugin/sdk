package lyrics

import (
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// A Line is a line of timed lyrics, with its translation if any, and
// when each of its words is sung.
type Line struct {
	At          time.Duration
	End         time.Duration
	Text        string
	Translation string
	Words       []Word
	// Timed says the words carry their own times instead of sharing
	// the line's time evenly.
	Timed bool
}

// A Word is a word of a line, or a character of Chinese or Japanese,
// with when it is sung.
type Word struct {
	Text       string
	Start, End time.Duration
}

var (
	lrcTime     = regexp.MustCompile(`\[(\d+):(\d+)(?:[.:](\d+))?\]`)
	lrcWordTime = regexp.MustCompile(`<(\d+):(\d+)(?:[.:](\d+))?>`)
)

const openWordEnd = -1

func lrcTimestamp(raw string, match []int) (time.Duration, bool) {
	minutes, minErr := strconv.ParseInt(raw[match[2]:match[3]], 10, 64)
	seconds, secErr := strconv.ParseInt(raw[match[4]:match[5]], 10, 64)
	// Leave room to move the same words to a repeated line timestamp.
	const maxSeconds = math.MaxInt64 / int64(time.Second) / 2
	if minErr != nil || secErr != nil || minutes > maxSeconds/60 || seconds > maxSeconds-minutes*60 {
		return 0, false
	}
	at := time.Duration(minutes*60+seconds) * time.Second
	if match[6] >= 0 {
		fraction := raw[match[6]:min(match[7], match[6]+9)]
		n, _ := strconv.Atoi(fraction)
		unit := time.Second
		for range len(fraction) {
			unit /= 10
		}
		at += time.Duration(n) * unit
	}
	return at, true
}

// parseLRC reads plain and enhanced LRC. Several line timestamps can
// repeat the same lyric, including its word timings.
func parseLRC(lrc string) []Line {
	var out []Line
	for _, raw := range strings.Split(lrc, "\n") {
		times := lrcTime.FindAllStringSubmatchIndex(raw, -1)
		if len(times) == 0 {
			continue
		}
		first, ok := lrcTimestamp(raw, times[0])
		if !ok {
			continue
		}
		line := parseLRCWords(strings.TrimSpace(raw[times[len(times)-1][1]:]), first)
		for i, m := range times {
			at, ok := lrcTimestamp(raw, m)
			if !ok {
				continue
			}
			l := line
			l.At = at
			if l.Timed && i > 0 {
				delta := at - first
				l.Words = append([]Word(nil), line.Words...)
				for i := range l.Words {
					w := &l.Words[i]
					w.Start += delta
					if w.End != openWordEnd {
						w.End += delta
					}
				}
			}
			out = append(out, l)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].At < out[j].At })
	return out
}

func parseLRCWords(raw string, at time.Duration) Line {
	times := lrcWordTime.FindAllStringSubmatchIndex(raw, -1)
	if len(times) == 0 {
		return Line{At: at, Text: raw}
	}
	var clean strings.Builder
	var words []Word
	valid := true
	add := func(part string, start, end time.Duration) {
		clean.WriteString(part)
		if n := len(words); n > 0 {
			previous := &words[n-1]
			if strings.TrimSpace(part) == "" {
				previous.Text += part
				if previous.End == previous.Start && end > start && previous.Start == start {
					previous.End = end
				}
				return
			}
			if previous.Start == start {
				previous.Text += part
				previous.End = end
				return
			}
		} else {
			part = strings.TrimLeftFunc(part, unicode.IsSpace)
		}
		if part != "" {
			words = append(words, Word{Text: part, Start: start, End: end})
		}
	}
	from, start := 0, at
	for _, m := range times {
		end, ok := lrcTimestamp(raw, m)
		valid = valid && ok && end >= start
		add(raw[from:m[0]], start, end)
		from, start = m[1], end
	}
	add(raw[from:], start, openWordEnd)
	line := Line{At: at, Text: strings.TrimSpace(clean.String())}
	if valid && len(words) > 0 {
		line.Words, line.Timed = words, true
	}
	return line
}

var (
	yrcLine = regexp.MustCompile(`^\[(\d+),(\d+)\]`)
	yrcWord = regexp.MustCompile(`\((\d+),(\d+),\d+\)([^(]*)`)
)

// parseYRC reads NetEase's word-timed lyrics: a line is
// "[start,length](start,length,0)word(start,length,0)word…", in
// milliseconds. Credits come as lines of JSON, which it leaves out.
func parseYRC(yrc string) []Line {
	ms := func(s string) time.Duration {
		n, _ := strconv.Atoi(s)
		return time.Duration(n) * time.Millisecond
	}
	var out []Line
	for _, raw := range strings.Split(yrc, "\n") {
		m := yrcLine.FindStringSubmatch(raw)
		if m == nil {
			continue
		}
		l := Line{At: ms(m[1]), Timed: true}
		l.End = l.At + ms(m[2])
		for _, w := range yrcWord.FindAllStringSubmatch(raw[len(m[0]):], -1) {
			start := ms(w[1])
			word := Word{Text: w[3], Start: start, End: start + ms(w[2])}
			if strings.TrimSpace(word.Text) == "" {
				// A space between words: it belongs to the word before.
				if n := len(l.Words); n > 0 {
					l.Words[n-1].Text += " "
				}
				continue
			}
			l.Words = append(l.Words, word)
		}
		for _, w := range l.Words {
			l.Text += w.Text
		}
		l.Text = strings.TrimSpace(l.Text)
		if l.Text != "" {
			out = append(out, l)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].At < out[j].At })
	return out
}

// Build makes the lines to show from YRC or LRC, with the translation
// of each. Enhanced LRC and YRC supply their own word times.
func Build(lrc, translation, yrc string) []Line {
	var lines []Line
	if yrc != "" {
		lines = parseYRC(yrc)
	}
	if len(lines) == 0 {
		for _, l := range parseLRC(lrc) {
			if l.Text != "" {
				lines = append(lines, l)
			}
		}
		for i := range lines {
			l := &lines[i]
			end := l.At + 6*time.Second
			if l.Timed {
				w := &l.Words[len(l.Words)-1]
				if w.End <= w.Start {
					// Equal line timestamps may show bilingual lyrics together.
					// Look past them for the next boundary for this word.
					next := sort.Search(len(lines), func(j int) bool { return lines[j].At > l.At })
					if next < len(lines) && lines[next].At > w.Start {
						end = lines[next].At
					} else if end <= w.Start {
						end = w.Start + time.Second
					}
					w.End = end
				}
				l.End = w.End
				continue
			}
			if i+1 < len(lines) {
				end = min(end, lines[i+1].At)
			}
			l.End = end
			l.Words = SpreadWords(l.Text, l.At, end)
		}
	}
	// Translations go to the line nearest their time: word-timed lines
	// start a little off the timed lines the translation follows.
	for _, t := range parseLRC(translation) {
		if t.Text == "" {
			continue
		}
		best, bestGap := -1, 1500*time.Millisecond
		for i := range lines {
			gap := lines[i].At - t.At
			if gap < 0 {
				gap = -gap
			}
			if gap < bestGap {
				best, bestGap = i, gap
			}
		}
		if best >= 0 && lines[best].Translation == "" {
			lines[best].Translation = t.Text
		}
	}
	return lines
}

// mergeLyrics pairs timed lines with their translations, without words'
// own times.
func mergeLyrics(lrc, translation string) []Line {
	return Build(lrc, translation, "")
}

// SpreadWords splits text into words, each Chinese, Japanese or Korean
// character one of them, and shares the time from start to end among them
// by their lengths, for lines whose words have no times of their own.
func SpreadWords(text string, start, end time.Duration) []Word {
	var words []string
	var cur strings.Builder
	flush := func() {
		if cur.Len() > 0 {
			words = append(words, cur.String())
			cur.Reset()
		}
	}
	for _, r := range text {
		switch {
		case unicode.IsSpace(r):
			if cur.Len() > 0 {
				cur.WriteRune(' ')
				flush()
			}
		case isCJK(r):
			flush()
			words = append(words, string(r))
		default:
			cur.WriteRune(r)
		}
	}
	flush()
	if len(words) == 0 {
		return nil
	}
	total := 0
	for _, w := range words {
		total += utf8.RuneCountInString(strings.TrimSpace(w))
	}
	// Singing takes most of the line, not the pause before the next.
	span := time.Duration(float64(end-start) * 0.85)
	out := make([]Word, len(words))
	at := start
	for i, w := range words {
		d := span * time.Duration(utf8.RuneCountInString(strings.TrimSpace(w))) / time.Duration(max(total, 1))
		out[i] = Word{Text: w, Start: at, End: at + d}
		at += d
	}
	return out
}

func isCJK(r rune) bool {
	return unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul)
}

// Index returns the line sung at pos, or -1 before the first.
func Index(lines []Line, pos time.Duration) int {
	i := sort.Search(len(lines), func(i int) bool { return lines[i].At > pos })
	return i - 1
}

// A Quiet is a stretch of a song with nothing sung: its intro, an
// interlude, or its outro.
type Quiet struct {
	From, To time.Duration
}

// Quiets returns the stretches of a song length long, of at least least,
// in which none of lines is sung. Credits, as 作词 and 作曲, are not sung.
func Quiets(lines []Line, length, least time.Duration) []Quiet {
	var out []Quiet
	add := func(from, to time.Duration) {
		if to-from >= least {
			out = append(out, Quiet{from, to})
		}
	}
	at := time.Duration(0)
	sung := false
	for _, l := range lines {
		if IsCredit(l.Text) {
			continue
		}
		add(at, l.At)
		at, sung = max(at, l.End), true
	}
	if sung && length > 0 {
		add(at, length)
	}
	return out
}

// creditNames are what credit lines begin with.
var creditNames = []string{"作词", "作曲", "编曲", "制作", "监制", "混音", "录音", "母带", "和声", "吉他", "贝斯", "鼓", "键盘", "弦乐", "出品", "发行", "OP", "SP", "词", "曲", "Lyrics", "Music", "Composer", "Arranger", "Producer"}

// IsCredit reports whether a line names who made the song, as "作词 :
// 林夕", rather than being sung.
func IsCredit(text string) bool {
	i := strings.IndexAny(text, ":：")
	if i <= 0 || utf8.RuneCountInString(text[:i]) > 12 {
		return false
	}
	head := strings.TrimSpace(text[:i])
	for _, n := range creditNames {
		// A name of one character, as 词, is the whole of the head.
		if head == n || utf8.RuneCountInString(n) > 1 && strings.HasPrefix(head, n) {
			return true
		}
	}
	return false
}
