package lyrics

import (
	"slices"
	"testing"
	"time"
)

// Enhanced LRC used to show inline timestamps instead of highlighting each word at its own time.
func TestEnhancedLRCWordTiming(t *testing.T) {
	const ms = time.Millisecond
	lrc := "[00:10.00]<00:10.250>你<00:10.42> <00:10.42>好<00:11.5>\n" +
		"[00:12.00]普通歌词\n[00:14]<00:14> <00:14>\n"
	lines := Build(lrc, "[00:10]Hello", "")
	if len(lines) != 2 {
		t.Fatalf("got %d lyric lines, want 2: %+v", len(lines), lines)
	}
	got := lines[0]
	if !got.Timed || got.At != 10000*ms || got.End != 11500*ms || got.Text != "你 好" || got.Translation != "Hello" || lines[1].Timed {
		t.Fatalf("line metadata: %+v, second line: %+v", got, lines[1])
	}
	want := []Word{{"你 ", 10250 * ms, 10420 * ms}, {"好", 10420 * ms, 11500 * ms}}
	if !slices.Equal(got.Words, want) {
		t.Errorf("words = %+v, want %+v", got.Words, want)
	}
}

// An omitted end marker uses the next later lyric or a fallback at the end of the song.
func TestEnhancedLRCOpenWordEnd(t *testing.T) {
	const s = time.Second
	lines := Build("[00:02][00:10]Hi <00:03>there\n[00:02]你好\n[00:06]普通\n[00:18]下一句", "", "")
	if len(lines) != 5 {
		t.Fatalf("got %d lyric lines, want 5: %+v", len(lines), lines)
	}
	for _, tc := range []struct {
		index      int
		start, end time.Duration
	}{{0, 2 * s, 6 * s}, {3, 10 * s, 18 * s}} {
		l := lines[tc.index]
		want := []Word{{"Hi ", tc.start, tc.start + s}, {"there", tc.start + s, tc.end}}
		if !l.Timed || l.End != tc.end || !slices.Equal(l.Words, want) {
			t.Errorf("repeated lyric %d = %+v, want words %+v", tc.index, l, want)
		}
	}
	tail := Build("[00:02]<00:09>尾声", "", "")
	if len(tail) != 1 || !tail[0].Timed || tail[0].End != 10*s {
		t.Errorf("word with no later boundary: %+v", tail)
	}
}

// Backward word timestamps fall back to readable line timing and keep literal angle bracket text.
func TestEnhancedLRCInvalidWordOrder(t *testing.T) {
	lines := Build("[00:05]<00:05.8>Hi <00:05.2><3<00:06>\n", "", "")
	if len(lines) != 1 || lines[0].Timed || lines[0].Text != "Hi <3" || len(lines[0].Words) == 0 {
		t.Errorf("invalid word times did not fall back to line timing: %+v", lines)
	}
}

func TestParseLRC(t *testing.T) {
	lines := mergeLyrics("[00:01.000] 作词 : 某人\n[00:30.54]故事的小黄花\n[00:34.165][01:10.1]从出生那年就飘着\n[00:40.00]\n",
		"[00:30.54]The little yellow flower\n")
	if len(lines) != 4 {
		t.Fatalf("got %d lines: %+v", len(lines), lines)
	}
	if lines[1].At != 30540*time.Millisecond || lines[1].Translation != "The little yellow flower" {
		t.Errorf("line 1: %+v", lines[1])
	}
	if lines[3].At != 70100*time.Millisecond || lines[3].Text != "从出生那年就飘着" {
		t.Errorf("line 3: %+v", lines[3])
	}
	if i := Index(lines, 33*time.Second); i != 1 {
		t.Errorf("index at 33s = %d", i)
	}
	if i := Index(lines, 0); i != -1 {
		t.Errorf("index at 0 = %d", i)
	}
}

func TestParseYRC(t *testing.T) {
	yrc := `{"t":0,"c":[{"tx":"作词: "},{"tx":"某人"}]}
[13010,4780](13010,660,0)从(13670,670,0)不(14340,30,0) (14370,480,0)主
[17790,1770](17790,170,0)I(17960,450,0) (18410,290,0)love`
	lines := Build("", "[00:13.00]Never\n[00:17.80]我爱", yrc)
	if len(lines) != 2 || !lines[0].Timed {
		t.Fatalf("lines %+v", lines)
	}
	l := lines[0]
	if l.Text != "从不 主" || l.At != 13010*time.Millisecond || l.End != 17790*time.Millisecond {
		t.Errorf("line %q %v-%v", l.Text, l.At, l.End)
	}
	if len(l.Words) != 3 || l.Words[1].Text != "不 " || l.Words[2].Start != 14370*time.Millisecond {
		t.Errorf("words %+v", l.Words)
	}
	if l.Translation != "Never" || lines[1].Translation != "我爱" {
		t.Errorf("translations %q %q", l.Translation, lines[1].Translation)
	}
}

func TestSpreadWords(t *testing.T) {
	w := SpreadWords("我爱 you all", 0, 10*time.Second)
	got := []string{}
	for _, x := range w {
		got = append(got, x.Text)
	}
	if len(w) != 4 || got[0] != "我" || got[1] != "爱" || got[2] != "you " || got[3] != "all" {
		t.Fatalf("words %q", got)
	}
	if w[0].Start != 0 || w[3].End > 10*time.Second || w[1].Start != w[0].End {
		t.Errorf("times %+v", w)
	}
}

func TestQuiets(t *testing.T) {
	s := time.Second
	lines := []Line{
		{At: 0, End: 2 * s, Text: "作词 : 林夕"},
		{At: 2 * s, End: 4 * s, Text: "作曲：陈小霞"},
		{At: 20 * s, End: 25 * s, Text: "一"},
		{At: 26 * s, End: 30 * s, Text: "二"},
		{At: 45 * s, End: 50 * s, Text: "三"},
	}
	got := Quiets(lines, 60*s, 8*s)
	want := []Quiet{{0, 20 * s}, {30 * s, 45 * s}, {50 * s, 60 * s}}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("quiet %d: %v, want %v", i, got[i], want[i])
		}
	}
	if q := Quiets(nil, 60*s, 8*s); len(q) != 0 {
		t.Errorf("a song without lyrics: %v", q)
	}
}

func TestIsCredit(t *testing.T) {
	for text, want := range map[string]bool{
		"作词 : 林夕":            true,
		"作曲：陈小霞":             true,
		"编曲: 藤田淳平(Elements)": true,
		"Producer: 周杰伦":      true,
		"我说：你好":              false,
		"时间：是一把刀":            false,
		"悴んだ心 ふるえる眼差し":       false,
		"词：方文山":              true,
		"曲终人散：空余叹":           false,
	} {
		if IsCredit(text) != want {
			t.Errorf("%q: %v", text, !want)
		}
	}
}
