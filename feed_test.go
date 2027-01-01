package main

import (
	"image"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"

	"github.com/mattn/go-runewidth"
	"golang.org/x/image/draw"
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
	s, err := parseFeed([]byte(strings.ReplaceAll(sample, "&#27;", "&amp;#27;")), false)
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

func TestPaidStoryKeepsSection(t *testing.T) {
	for _, c := range []struct {
		link, section string
		cats          []string
	}{
		{"https://www.hs.fi/tiede/art-1.html", "Tiede", []string{"Tilaajille", "Tiede"}},
		{"https://www.hs.fi/talous/art-2.html", "Talous", []string{"tilaajille"}},
	} {
		feed := "<rss><channel><item><title>t</title><link>" + c.link + "</link><category>" +
			strings.Join(c.cats, "</category><category>") + "</category></item></channel></rss>"
		s, err := parseFeed([]byte(feed), false)
		if err != nil {
			t.Fatal(err)
		}
		if s[0].Section != c.section || !s[0].Paid {
			t.Errorf("%v: %+v", c.cats, s[0])
		}
	}
}

func TestAggregatorFeed(t *testing.T) {
	s, err := parseFeed([]byte(`<rss><channel>
<item><title>The &lt;dialog&gt; element</title><link>https://www.blog.example/2026/x.html</link>
 <pubDate>Thu, 31 Dec 2026 08:00:00 +0000</pubDate><comments>https://news.example/item?id=1</comments>
 <description><![CDATA[<a href="https://news.example/item?id=1">Comments</a>]]></description></item>
<item><title>Newer</title><link>https://b.example/</link><category>linux</category><category>mac</category>
 <pubDate>Fri, 01 Jan 2027 08:00:00 +0000</pubDate><comments>file:///etc/passwd</comments><description>Text</description></item>
</channel></rss>`), true)
	if err != nil {
		t.Fatal(err)
	}
	want := []Story{
		{Title: "The <dialog> element", Link: "https://www.blog.example/2026/x.html", Site: "blog.example", Comments: "https://news.example/item?id=1"},
		{Title: "Newer", Link: "https://b.example/", Site: "b.example", Section: "Linux", Summary: "Text"},
	}
	for i := range want {
		want[i].Time = s[i].Time
		if s[i] != want[i] {
			t.Errorf("got %+v, want %+v", s[i], want[i])
		}
	}
}

func TestPublicClientRefusesLocalAddress(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	r := fetchPicture(publicClient, Story{Link: srv.URL}, true)
	if r.err == nil || !strings.Contains(r.err.Error(), "not a public address") {
		t.Errorf("got %v", r.err)
	}
}

func TestPreviewsOnlyReachPublicAddresses(t *testing.T) {
	for ip, want := range map[string]bool{
		"8.8.8.8": true, "2606:4700::1": true, "127.0.0.1": false, "192.168.1.1": false, "169.254.1.1": false,
		"100.100.1.1": false, "::1": false, "::ffff:10.0.0.1": false, "64:ff9b::a00:1": false,
	} {
		if isPublic(netip.MustParseAddr(ip)) != want {
			t.Errorf("isPublic(%s) != %v", ip, want)
		}
	}
	custom := source{url: "https://feed.example/rss"}
	if previewClient(custom, "https://feed.example/a") != httpClient ||
		previewClient(custom, "https://other.example/a") != publicClient ||
		previewClient(builtinSources[1], "https://news.ycombinator.com/item?id=1") != publicClient {
		t.Error("wrong client")
	}
	if isWebURL("http://:8080/x") {
		t.Error("address without a host accepted")
	}
}

func TestPickSource(t *testing.T) {
	for feed, want := range map[string]string{
		"hn": "Hacker News", "https://lobste.rs/rss": "Lobsters", "https://x.example/rss": "x.example",
	} {
		if all, i, err := pickSource(feed); err != nil || all[i].name != want {
			t.Errorf("%s: %v %d %v", feed, all, i, err)
		}
	}
	if _, _, err := pickSource("nope"); err == nil {
		t.Error("unknown name accepted")
	}
}

func TestLateFeedOfOldSourceIsIgnored(t *testing.T) {
	a := &app{sources: builtinSources, src: 1, req: 2, tabs: []string{"All"}, loading: true}
	a.gotFeed(feedResult{req: 1, stories: []Story{{Link: "old"}}})
	if len(a.all) != 0 || !a.loading {
		t.Errorf("old source shown: %+v", a.all)
	}
	a.gotFeed(feedResult{req: 2, stories: []Story{{Link: "new"}}})
	if a.current() != "new" || len(a.tabs) != 1 || a.loading {
		t.Errorf("current %q, tabs %q", a.current(), a.tabs)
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

func TestDecoderPanicBecomesError(t *testing.T) {
	image.RegisterFormat("boom", "BOOM",
		func(io.Reader) (image.Image, error) { panic("bad image") },
		func(io.Reader) (image.Config, error) { return image.Config{Width: 1, Height: 1}, nil })
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, "BOOM")
	}))
	defer srv.Close()
	r := fetchPicture(httpClient, Story{Link: "story", Summary: "s", Image: srv.URL}, true)
	if r.err == nil || r.link != "story" {
		t.Errorf("got %+v", r)
	}
}

func TestFitCells(t *testing.T) {
	c, r := fitCells(image.NewRGBA(image.Rect(0, 0, 1600, 900)), 60, 12, 8, 16)
	if r != 12 || c < 42 || c > 43 {
		t.Errorf("got %dx%d", c, r)
	}
}

func TestHalftoneDotsGrowWithBrightness(t *testing.T) {
	src := image.NewGray(image.Rect(0, 0, 90, 30))
	for i := range src.Pix {
		src.Pix[i] = uint8(i % 90 / 30 * 127)
	}
	for _, pitch := range []int{3, 4, 5} {
		out := halftone(src, 9*pitch, 3*pitch, pitch)
		if out.Bounds() != image.Rect(0, 0, 9*pitch, 3*pitch) {
			t.Fatalf("size %v", out.Bounds())
		}
		sum := func(square int) (n int) {
			for i := 0; i < pitch*pitch; i++ {
				n += int(out.ColorIndexAt(square*pitch+i%pitch, pitch+i/pitch))
			}
			return n
		}
		if dark, mid, light := sum(1), sum(4), sum(7); dark != 0 || mid <= dark || light != 15*pitch*pitch || mid >= light {
			t.Errorf("pitch %d: %d %d %d", pitch, dark, mid, light)
		}
	}
	halftone(image.NewGray(image.Rect(0, 0, 1, 1)), 1, 1, 4) // smaller than one dot
}

func TestHalftoneKeepsLogosVisible(t *testing.T) {
	clear := image.NewRGBA(image.Rect(0, 0, 100, 100))
	white := image.NewRGBA(clear.Bounds())
	draw.Draw(white, white.Bounds(), image.White, image.Point{}, draw.Src)
	for name, img := range map[string]*image.RGBA{"transparent": clear, "white": white} {
		draw.Draw(img, image.Rect(45, 45, 55, 55), image.Black, image.Point{}, draw.Src)
		out := halftone(img, 400, 400, 4)
		if bg, logo := out.ColorIndexAt(21, 21), out.ColorIndexAt(201, 201); bg != 15 || logo != 0 {
			t.Errorf("%s: background %d, logo %d", name, bg, logo)
		}
	}
}

func TestPictureSizeInCellsOnlyWhenCellSizeIsUnknown(t *testing.T) {
	img := image.NewGray(image.Rect(0, 0, 160, 90))
	known, _ := placeImage(img, 10, 5, 16, 34)
	guess, _ := placeImage(img, 10, 5, defaultCellW, defaultCellH)
	if strings.Contains(known, "c=10,r=5,") || !strings.Contains(guess, "c=10,r=5,") {
		t.Errorf("known %q, guess %q", known[:50], guess[:50])
	}
}

func TestPictureSequenceIsCachedPerSize(t *testing.T) {
	p := &picture{img: image.NewRGBA(image.Rect(0, 0, 160, 90))}
	small, err := p.sequence(10, 5, 8, 16)
	if err != nil {
		t.Fatal(err)
	}
	if big, _ := p.sequence(10, 5, 16, 32); big == small {
		t.Error("a new cell size must encode again")
	}
	p.img = nil // encoding again would panic
	if s, err := p.sequence(10, 5, 16, 32); err != nil || s == "" {
		t.Errorf("not cached: %v", err)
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
