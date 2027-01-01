package main

import (
	"image"
	"strings"
	"testing"

	"github.com/mattn/go-runewidth"
)

const sample = `<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0" xmlns:media="http://search.yahoo.com/mrss/"><channel><title>t</title>
<item><title>Vanha juttu</title><link>https://www.hs.fi/talous/art-1.html</link>
 <pubDate>Thu, 31 Dec 2026 08:00:00 +0200</pubDate><media:content url="https://img.example/a.webp" medium="image"/></item>
<item><title><![CDATA[Uusi &amp; <b>tärkeä</b>]]>&#27;[2J</title><link>https://www.hs.fi/art-2.html</link><category>politiikka</category>
 <description><![CDATA[<img src="https://img.example/b.jpg?a=1&amp;b=2"><p>Hyvää päivää</p>]]></description>
 <pubDate>Fri, 1 Jan 2027 08:00:00 +0200</pubDate></item>
<item><title>Paha linkki</title><link>file:///etc/passwd</link></item>
<item><title>Ääni</title><link>https://www.hs.fi/kulttuuri/art-3.html</link><enclosure url="https://x.example/a.mp3" type="audio/mpeg"/></item>
</channel></rss>`

func TestParseFeed(t *testing.T) {
	// A raw escape character is not valid XML, so add it as HTML-encoded text.
	s, err := parseFeed([]byte(strings.ReplaceAll(sample, "&#27;", "&amp;#27;")))
	if err != nil {
		t.Fatal(err)
	}
	if len(s) != 3 {
		t.Fatalf("got %d stories, want 3 (file: link must be dropped)", len(s))
	}
	if s[0].Title != "Uusi & tärkeä [2J" && s[0].Title != "Uusi & tärkeä[2J" {
		t.Errorf("title %q", s[0].Title)
	}
	if s[0].Image != "https://img.example/b.jpg?a=1&b=2" || s[0].Summary != "Hyvää päivää" || s[0].Section != "Politiikka" {
		t.Errorf("story %+v", s[0])
	}
	if s[1].Section != "Talous" || s[1].Image == "" {
		t.Errorf("story %+v", s[1])
	}
	if s[2].Image != "" {
		t.Errorf("audio used as image: %q", s[2].Image)
	}
}

func TestWrapAndPad(t *testing.T) {
	for _, l := range wrap("Lentokonesuihkuturbiinimoottoriapumekaanikko aliupseerioppilas ä ö 日本語", 11) {
		if runewidth.StringWidth(l) > 11 {
			t.Errorf("too wide: %q", l)
		}
	}
	if w := runewidth.StringWidth(pad("日本語日本語", 7)); w != 7 {
		t.Errorf("pad width %d", w)
	}
}

func TestFitCells(t *testing.T) {
	c, r := fitCells(image.NewRGBA(image.Rect(0, 0, 1600, 900)), 60, 12, 8, 16)
	if r != 12 || c < 42 || c > 43 {
		t.Errorf("got %dx%d", c, r)
	}
}

func TestParseKey(t *testing.T) {
	for in, want := range map[string]string{
		"\x1b[A": "up", "\x1b[6~": "pgdn", "\x1b[Z": "shift-tab", "j": "j",
		"\x1b_Gi=7002;OK\x1b\\": "graphics-ok", "\x1b_Gi=7002;ENOTSUP\x1b\\": "",
	} {
		if k, n := parseKey([]byte(in)); k != want || n != len(in) {
			t.Errorf("%q: %q, %d", in, k, n)
		}
	}
	if _, n := parseKey([]byte("\x1b_Gi=70")); n != 0 {
		t.Error("partial reply must wait for more input")
	}
}
