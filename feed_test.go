package main

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"strings"
	"testing"
	"time"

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
	s, err := parseFeed([]byte(strings.ReplaceAll(sample, "&#27;", "&amp;#27;")), builtinSources[0])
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
		s, err := parseFeed([]byte(feed), builtinSources[0])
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
</channel></rss>`), builtinSources[1])
	if err != nil {
		t.Fatal(err)
	}
	want := []Story{
		{Title: "The <dialog> element", Link: "https://www.blog.example/2026/x.html", Site: "blog.example", Comments: "https://news.example/item?id=1"},
		{Title: "Newer", Link: "https://b.example/", Site: "b.example", Section: "Linux", Summary: "Text"},
	}
	for i := range want {
		want[i].Time, want[i].FeedHost = s[i].Time, s[i].FeedHost
		if s[i] != want[i] {
			t.Errorf("got %+v, want %+v", s[i], want[i])
		}
	}
}

func TestPublicClientRefusesLocalAddress(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	r := fetchPicture(builtinSources[1], Story{Link: srv.URL}, true)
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
	if isWebURL("http://:8080/x") {
		t.Error("address without a host accepted")
	}
}

const atomSample = `<?xml version="1.0"?><feed xmlns="http://www.w3.org/2005/Atom"><title>My &amp; blog</title>
<entry><title>Use of &lt;div&gt;</title><link rel="self" href="https://blog.example/x.atom"/><link href="/2026/old"/>
 <updated>2026-12-30T10:00:00Z</updated><content type="html">&lt;p&gt;Hello &lt;b&gt;there&lt;/b&gt;&lt;/p&gt;</content></entry>
<entry><title type="html">New &amp;amp; &lt;i&gt;shiny&lt;/i&gt;</title><link rel="alternate" href="https://blog.example/new"/>
 <published>2027-01-01T10:00:00.5+02:00</published><category term="go"/><summary type="xhtml"><div>Short <b>text</b></div></summary></entry></feed>`

func TestAtomFeed(t *testing.T) {
	s, err := parseFeed([]byte(atomSample), source{url: "https://blog.example/feed"})
	if err != nil || len(s) != 2 {
		t.Fatal(err, s)
	}
	want := []Story{
		{Title: "New & shiny", Link: "https://blog.example/new", Site: "blog.example", Section: "Go", Summary: "Short text"},
		{Title: "Use of <div>", Link: "https://blog.example/2026/old", Site: "blog.example", Summary: "Hello there"},
	}
	for i := range want {
		if s[i].Time.IsZero() {
			t.Error("no time")
		}
		want[i].Time, want[i].FeedHost = s[i].Time, s[i].FeedHost
		if s[i] != want[i] {
			t.Errorf("got %+v, want %+v", s[i], want[i])
		}
	}
}

func TestPreviewsOfOwnFeedStayOnItsHost(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/away" { // localhost is another name than 127.0.0.1
			http.Redirect(w, r, "http://"+strings.Replace(r.Host, "127.0.0.1", "localhost", 1)+"/page", http.StatusFound)
			return
		}
		io.WriteString(w, `<meta property="og:description" content="Hello">`)
	}))
	defer srv.Close()
	local, other := source{url: srv.URL + "/feed"}, source{url: "https://blog.example/feed"}
	for _, c := range []struct {
		name    string
		src     source
		story   Story
		allowed bool
	}{
		{"own host", local, Story{Link: srv.URL + "/page"}, true},
		{"host the feed redirected to", other, Story{Link: srv.URL + "/page", FeedHost: "127.0.0.1"}, true},
		{"redirect to another host", local, Story{Link: srv.URL + "/away"}, false},
		{"another host", other, Story{Link: srv.URL + "/page"}, false},
		{"picture on another host", other, Story{Link: "https://blog.example/a", Summary: "s", Image: srv.URL}, false},
		{"aggregator", source{url: srv.URL, aggregator: true}, Story{Link: srv.URL + "/page", FeedHost: "127.0.0.1"}, false},
	} {
		r := fetchPicture(c.src, c.story, true)
		if c.allowed && (r.err != nil || r.summary != "Hello") {
			t.Errorf("%s: refused: %v", c.name, r.err)
		}
		if !c.allowed && (r.err == nil || !strings.Contains(r.err.Error(), "not a public address")) {
			t.Errorf("%s: got %v", c.name, r.err)
		}
	}
}

func TestStoryWithBrokenLinkIsSkipped(t *testing.T) {
	s, err := parseFeed([]byte(`<rss><channel><item><title>Bad</title><link>https://a.example/save-100%-now</link></item>
		<item><title>Good</title><link>https://a.example/x</link></item></channel></rss>`), source{url: "https://a.example/feed"})
	if err != nil || len(s) != 1 || s[0].Title != "Good" {
		t.Errorf("%+v %v", s, err)
	}
}

func TestFeedVariants(t *testing.T) {
	for name, c := range map[string]struct{ feed, link, comments string }{
		"namespaced twins": {`<rss xmlns:atom="http://www.w3.org/2005/Atom" xmlns:slash="s" xmlns:media="m"><channel><item>
			<media:title>Wrong</media:title><title>Right</title><media:title>Wrong</media:title>
			<link>https://a.example/x</link><atom:link rel="replies" href="https://a.example/r"/>
			<comments>https://a.example/x#comments</comments><slash:comments>3</slash:comments></item></channel></rss>`,
			"https://a.example/x", "https://a.example/x#comments"},
		"RSS 1.0": {`<rdf:RDF xmlns:rdf="r" xmlns="http://purl.org/rss/1.0/" xmlns:dc="http://purl.org/dc/elements/1.1/"><channel><title>t</title></channel>
			<item><title>Right</title><link>https://a.example/x</link><dc:date>2027-01-01T10:00:00Z</dc:date></item></rdf:RDF>`,
			"https://a.example/x", ""},
		"xml:base": {`<feed xmlns="http://www.w3.org/2005/Atom" xml:base="https://a.example/"><entry xml:base="2026/"><title>Right</title><link href="x"/></entry></feed>`,
			"https://a.example/2026/x", ""},
		"password": {`<rss><channel><item><title>Right</title><link>/x</link></item></channel></rss>`, "https://h.example/x", ""},
	} {
		s, err := parseFeed([]byte(c.feed), source{url: "https://user:pass@h.example/feed"})
		if err != nil {
			t.Errorf("%s: %v", name, err)
		} else if s[0].Title != "Right" || s[0].Link != c.link || s[0].Comments != c.comments || (name == "RSS 1.0" && s[0].Time.IsZero()) {
			t.Errorf("%s: %+v", name, s[0])
		}
	}
}

func TestHandEditedFeedsFileIsKept(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", "")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/old" {
			http.Redirect(w, r, "/new/feed", http.StatusFound)
			return
		}
		io.WriteString(w, `<rss><channel><title>T</title><item><title>t</title><link>x</link></item></channel></rss>`)
	}))
	defer srv.Close()
	mine := "# my feeds\nhttps://a.example/feed\tA name that is much longer than the header\nhttp//typo.example Typo"
	if err := writeConfig("feeds", mine); err != nil {
		t.Fatal(err)
	}
	if _, _, err := addFeed(context.Background(), srv.URL+"/old"); err != nil {
		t.Fatal(err)
	}
	all, _ := loadSources()
	if len(all) != 5 || !strings.HasPrefix(all[3].name, "A name that") {
		t.Fatalf("%+v", all)
	}
	if s, err := fetchFeed(context.Background(), all[4]); err != nil || s[0].Link != srv.URL+"/new/x" {
		t.Errorf("link after a redirect: %+v %v", s, err)
	}
	if _, err := removeFeed("5"); err != nil {
		t.Fatal(err)
	}
	if b, _ := readConfig("feeds"); string(b) != mine+"\n" {
		t.Errorf("file changed: %q", b)
	}
	dir, _ := os.UserConfigDir()
	files, _ := os.ReadDir(dir + "/uutiset")
	info, err := files[0].Info()
	if err != nil || len(files) != 1 || info.Mode().Perm() != 0o600 {
		t.Errorf("files %v, %v %v", files, info.Mode(), err)
	}
}

func TestSettingsMoveFromTheOldName(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", "")
	base, _ := os.UserConfigDir()
	save := func(app, text string) {
		if err := errors.Join(os.MkdirAll(base+"/"+app, 0o755), os.WriteFile(base+"/"+app+"/feeds", []byte(text), 0o600)); err != nil {
			t.Fatal(err)
		}
	}
	save("hsnews", "old")
	os.Chmod(base, 0o500)
	b, err := readConfig("feeds")
	os.Chmod(base, 0o700)
	if string(b) != "old" || err != nil {
		t.Errorf("not read from a folder that cannot be moved: %q %v", b, err)
	}
	if b, err := readConfig("feeds"); string(b) != "old" || err != nil {
		t.Errorf("not moved: %q %v", b, err)
	}
	save("hsnews", "older")
	if b, err := readConfig("feeds"); string(b) != "old" || err != nil {
		t.Errorf("newer settings replaced: %q %v", b, err)
	}
}

func TestAddAndRemoveFeed(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", "")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/page" {
			io.WriteString(w, "<html><body>Not a feed</body></html>")
			return
		}
		io.WriteString(w, atomSample)
	}))
	defer srv.Close()
	add := func(path string) error { _, _, err := addFeed(context.Background(), srv.URL+path); return err }
	if err := add("/page"); err == nil || !strings.Contains(err.Error(), "normal web page") {
		t.Errorf("web page: %v", err)
	}
	for _, p := range []string{"/a", "/b", "/c", "/d", "/e", "/f"} {
		if err := add(p); err != nil {
			t.Fatal(err)
		}
	}
	if add("/a") == nil || add("/g") == nil {
		t.Error("duplicate or tenth source accepted")
	}
	if _, err := removeFeed("1"); err == nil {
		t.Error("built-in source removed")
	}
	if _, err := removeFeed("4"); err != nil {
		t.Error(err)
	}
	if _, err := removeFeed(srv.URL + "/f"); err != nil {
		t.Error(err)
	}
	all, err := loadSources()
	if err != nil || len(all) != 7 || all[3].url != srv.URL+"/b" || all[3].name != "My & blog" {
		t.Errorf("%+v %v", all, err)
	}
	if err := writeConfig("source", srv.URL+"/b\n"); err != nil || savedSource(all) != srv.URL+"/b" {
		t.Error("own feed not remembered", err)
	}
	if savedSource(builtinSources) != "hs" {
		t.Error("removed feed still chosen")
	}
}

func TestStripAlwaysShowsTheChosenLabel(t *testing.T) {
	labels := []string{"1 Helsingin Sanomat", "2 Hacker News", "3 Lobsters", "4 A very long feed name…"}
	for chosen, label := range labels {
		for _, w := range []int{1, 20, 40, 66, 200} {
			s := strip(labels, chosen, w, "<", ">")
			plain := strings.NewReplacer("<", "", ">", "", reset, "").Replace(s)
			if runewidth.StringWidth(plain) != w || (w >= 40 && !strings.Contains(s, "< "+label)) {
				t.Errorf("chosen %d, width %d: %q", chosen, w, plain)
			}
		}
	}
}

func TestPickSource(t *testing.T) {
	for feed, want := range map[string]string{
		"hn": "Hacker News", "https://lobste.rs/rss": "Lobsters", "https://x.example/rss": "x.example",
	} {
		if all, i, err := pickSource(builtinSources, feed); err != nil || all[i].name != want {
			t.Errorf("%s: %v %d %v", feed, all, i, err)
		}
	}
	if _, _, err := pickSource(builtinSources, "nope"); err == nil {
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
	r := fetchPicture(source{url: srv.URL}, Story{Link: "story", Summary: "s", Image: srv.URL}, true)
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

func TestPicturesAreKeptSmall(t *testing.T) {
	for _, c := range []struct{ w, h, wantW, wantH int }{{3000, 2000, 1000, 666}, {1500, 3000, 500, 1000}, {1200, 630, 1200, 630}, {5000, 1, 1000, 1}, {1, 20000, 1, 1000}, {20000, 2500, 1000, 125}} {
		var buf bytes.Buffer
		png.Encode(&buf, image.NewNRGBA(image.Rect(0, 0, c.w, c.h))) // transparent
		img, err := decodeImage(buf.Bytes())
		if err != nil {
			t.Fatal(err)
		}
		gray, ok := img.(*image.Gray)
		if !ok || gray.Bounds() != image.Rect(0, 0, c.wantW, c.wantH) || gray.Pix[0] != 255 {
			t.Errorf("%dx%d became %T %v", c.w, c.h, img, img.Bounds())
		}
	}
}

func TestExtremePicturesAreRefused(t *testing.T) {
	for _, r := range []image.Rectangle{image.Rect(0, 0, 20001, 1), image.Rect(0, 0, 1, 20001)} {
		var buf bytes.Buffer
		png.Encode(&buf, image.NewGray(r))
		if _, err := decodeImage(buf.Bytes()); err == nil {
			t.Errorf("%v accepted", r)
		}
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

func TestParseTime(t *testing.T) {
	home := time.Local
	defer func() { time.Local = home }()
	time.Local = time.UTC
	want := time.Date(2026, 12, 3, 15, 38, 0, 0, time.UTC)
	for _, s := range []string{
		"Thu, 03 Dec 2026 15:38:00 +0000",
		"Thu, 3 Dec 2026 17:38:00 +0200",
		"Thu, 03 Dec 2026 15:38:00 GMT",
		"Thu, 3 Dec 2026 15:38:00 UTC",
		" Thu, 03 Dec 2026 15:38 GMT\n",
		"Thu, 3 Dec 2026 17:38 +0200",
		"3 Dec 2026 15:38:00 GMT",
		"03 Dec 26 15:38 GMT",
		"THU, 03 DEC 2026 15:38:00 GMT",
		"Thu, 03 Dec 2026 10:38:00 EST",
		"Thu, 03 Dec 2026 08:38 PDT",
		"Thu, 03 Dec 2026 16:38 CET",
		"2026-12-03T15:38:00Z",
		"2026-12-03T17:38:00.000+02:00",
	} {
		if got := parseTime(s); !got.Equal(want) {
			t.Errorf("%q: %v", s, got)
		}
	}
	// CST is also China's time, so the computer's own zone goes first.
	time.Local = time.FixedZone("CST", 8*60*60)
	if got := parseTime("Thu, 03 Dec 2026 23:38:00 CST"); !got.Equal(want) {
		t.Errorf("own zone: %v", got)
	}
	if got := parseTime("MON, 05 OCT 2026 10:00:00 GMT"); !got.Equal(time.Date(2026, 10, 5, 10, 0, 0, 0, time.UTC)) {
		t.Errorf("upper case: %v", got)
	}
	// The long one must also fail fast: a feed can be 10 MB.
	for _, s := range []string{"", "yesterday", "Thu, 03 Dec 2026 15:38:00 +0000 (" + strings.Repeat("a", 5<<20) + ")"} {
		if got := parseTime(s); !got.IsZero() {
			t.Errorf("not a date: %.40q %v", s, got)
		}
	}
}
