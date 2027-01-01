package main

import (
	"bytes"
	"cmp"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strings"
	"syscall"
	"time"
	"unicode"
)

const userAgent = "uutiset/1.0 (personal terminal RSS reader)"

// Story is one feed item, already cleaned for terminal display.
type Story struct {
	Title, Summary, Link, Section, Image string
	Comments                             string // discussion page, if any
	Site                                 string // the linked site; empty for HS
	FeedHost                             string // host that served the feed
	Time                                 time.Time
	Paid                                 bool
}

// paidCategory marks subscriber-only stories in HS feeds; it is not a section.
const paidCategory = "Tilaajille"

func (s Story) label() string {
	var parts []string
	for _, p := range []string{s.Section, s.Site} {
		if p != "" {
			parts = append(parts, p)
		}
	}
	if s.Paid {
		parts = append(parts, paidCategory)
	}
	return strings.Join(parts, " · ")
}

type rssMedia struct {
	URL    string `xml:"url,attr"`
	Type   string `xml:"type,attr"`
	Medium string `xml:"medium,attr"`
}

// rssText collects elements that share a local name, such as title and
// media:title.
type rssText []struct {
	XMLName xml.Name
	Text    string `xml:",chardata"`
}

// in returns the text of the element in the given namespace, or the first text
// there is.
func (t rssText) in(space string) string {
	first := ""
	for _, e := range t {
		if e.XMLName.Space == space {
			return e.Text
		}
		first = cmp.Or(first, strings.TrimSpace(e.Text))
	}
	return first
}

type rssItem struct {
	XMLName     xml.Name
	Base        string     `xml:"base,attr"`
	Title       rssText    `xml:"title"`
	Link        rssText    `xml:"link"`
	Description rssText    `xml:"description"`
	Comments    rssText    `xml:"comments"`
	PubDate     string     `xml:"pubDate"`
	Date        string     `xml:"http://purl.org/dc/elements/1.1/ date"`
	Categories  []string   `xml:"category"`
	Enclosures  []rssMedia `xml:"enclosure"`
	Media       []rssMedia `xml:"http://search.yahoo.com/mrss/ content"`
	Thumbs      []rssMedia `xml:"http://search.yahoo.com/mrss/ thumbnail"`
	GroupMedia  []rssMedia `xml:"http://search.yahoo.com/mrss/ group>content"`
}

// rssDoc holds an RSS or an Atom feed.
type rssDoc struct {
	Base      string      `xml:"base,attr"`
	RSSTitle  rssText     `xml:"channel>title"`
	Items     []rssItem   `xml:"channel>item"`
	RDFItems  []rssItem   `xml:"item"` // RSS 1.0
	AtomTitle atomText    `xml:"http://www.w3.org/2005/Atom title"`
	Entries   []atomEntry `xml:"http://www.w3.org/2005/Atom entry"`
}

func (d rssDoc) title() string {
	return cleanText(cmp.Or(d.RSSTitle.in(""), d.AtomTitle.html()))
}

type atomText struct {
	Type  string `xml:"type,attr"`
	Text  string `xml:",chardata"`
	Inner string `xml:",innerxml"`
}

func (t atomText) html() string {
	switch t.Type {
	case "html", "text/html":
		return t.Text
	case "xhtml":
		return t.Inner
	}
	return html.EscapeString(t.Text)
}

type atomEntry struct {
	Base    string   `xml:"base,attr"`
	Title   atomText `xml:"http://www.w3.org/2005/Atom title"`
	Summary atomText `xml:"http://www.w3.org/2005/Atom summary"`
	Content atomText `xml:"http://www.w3.org/2005/Atom content"`
	Links   []struct {
		Href string `xml:"href,attr"`
		Rel  string `xml:"rel,attr"`
	} `xml:"http://www.w3.org/2005/Atom link"`
	Published  string `xml:"http://www.w3.org/2005/Atom published"`
	Updated    string `xml:"http://www.w3.org/2005/Atom updated"`
	Categories []struct {
		Term  string `xml:"term,attr"`
		Label string `xml:"label,attr"`
	} `xml:"http://www.w3.org/2005/Atom category"`
}

func (e atomEntry) item() rssItem {
	it := rssItem{
		Base:        e.Base,
		Title:       rssText{{Text: e.Title.html()}},
		Description: rssText{{Text: cmp.Or(e.Summary.html(), e.Content.html())}},
		PubDate:     cmp.Or(e.Published, e.Updated),
	}
	for _, l := range e.Links {
		if l.Rel == "" || l.Rel == "alternate" {
			it.Link = rssText{{Text: l.Href}}
			break
		}
	}
	for _, c := range e.Categories {
		it.Categories = append(it.Categories, cmp.Or(c.Label, c.Term))
	}
	return it
}

var httpClient = &http.Client{Timeout: 20 * time.Second}

var nonPublic = []netip.Prefix{
	netip.MustParsePrefix("100.64.0.0/10"), // carrier NAT and Tailscale
	netip.MustParsePrefix("64:ff9b::/96"),  // NAT64, can hide a private IPv4 address
	netip.MustParsePrefix("64:ff9b:1::/48"),
}

func isPublic(ip netip.Addr) bool {
	ip = ip.Unmap()
	return ip.IsGlobalUnicast() && !ip.IsPrivate() &&
		!slices.ContainsFunc(nonPublic, func(p netip.Prefix) bool { return p.Contains(ip) })
}

// publicDialer refuses addresses on this machine or the local network.
var publicDialer = &net.Dialer{Timeout: 10 * time.Second, Control: func(_, address string, _ syscall.RawConn) error {
	ap, err := netip.ParseAddrPort(address)
	if err != nil {
		return err
	}
	if !isPublic(ap.Addr()) {
		return fmt.Errorf("%s is not a public address", ap.Addr())
	}
	return nil
}}

// previewClient loads pages and pictures that a feed links to. Strangers may
// have chosen those links, so only HS and the feed's own host may be on the
// local network. The check runs for every connection, also after a redirect.
// shortcut: also refuses a local HTTP proxy, allow it if someone needs one.
func previewClient(src source, s Story) *http.Client {
	if src.key == "hs" {
		return httpClient
	}
	var own []string
	if u, err := url.Parse(src.url); err == nil && !src.aggregator {
		own = []string{u.Hostname(), s.FeedHost}
	}
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.DisableKeepAlives = true // the client is used for one story
	t.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, _, err := net.SplitHostPort(addr)
		if err == nil && slices.ContainsFunc(own, func(h string) bool { return strings.EqualFold(h, host) }) {
			return (&net.Dialer{Timeout: 10 * time.Second}).DialContext(ctx, network, addr)
		}
		return publicDialer.DialContext(ctx, network, addr)
	}
	return &http.Client{Timeout: 20 * time.Second, Transport: t}
}

func httpGet(ctx context.Context, client *http.Client, u string, limit int64) (body []byte, final string, err error) {
	req, err := http.NewRequestWithContext(ctx, "GET", u, nil)
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("User-Agent", userAgent)
	resp, err := client.Do(req)
	if err != nil {
		// The full error repeats the address, which can hold a password or a key.
		var ue *url.Error
		if errors.As(err, &ue) {
			err = fmt.Errorf("%s: %w", req.URL.Hostname(), ue.Err)
		}
		return nil, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("server answered %s", resp.Status)
	}
	body, err = io.ReadAll(io.LimitReader(resp.Body, limit))
	return body, resp.Request.URL.String(), err
}

// guard turns a panic into an error. A panic in a goroutine would end the
// program without restoring the terminal.
func guard(err *error) {
	if r := recover(); r != nil {
		*err = fmt.Errorf("internal error: %v", r)
	}
}

func fetchFeed(ctx context.Context, src source) (stories []Story, err error) {
	defer guard(&err)
	body, final, err := httpGet(ctx, httpClient, src.url, 10<<20)
	if err != nil {
		return nil, err
	}
	src.url = final // relative links start from where a redirect led
	return parseFeed(body, src)
}

func decodeFeed(body []byte) (rssDoc, error) {
	dec := xml.NewDecoder(bytes.NewReader(body))
	dec.Strict = false
	dec.Entity = xml.HTMLEntity
	dec.CharsetReader = func(label string, in io.Reader) (io.Reader, error) {
		switch strings.ToLower(label) {
		case "utf-8", "utf8":
			return in, nil
		case "iso-8859-1", "latin1":
			raw, err := io.ReadAll(in)
			if err != nil {
				return nil, err
			}
			out := make([]rune, len(raw))
			for i, b := range raw {
				out[i] = rune(b)
			}
			return strings.NewReader(string(out)), nil
		}
		return nil, fmt.Errorf("unsupported charset %q", label)
	}
	var doc rssDoc
	if err := dec.Decode(&doc); err != nil {
		return doc, fmt.Errorf("this is not a readable RSS or Atom feed: %w", err)
	}
	doc.Items = append(doc.Items, doc.RDFItems...)
	for _, e := range doc.Entries {
		doc.Items = append(doc.Items, e.item())
	}
	return doc, nil
}

func parseFeed(body []byte, src source) ([]Story, error) {
	doc, err := decodeFeed(body)
	if err != nil {
		return nil, err
	}
	base, err := url.Parse(src.url)
	if err != nil {
		return nil, err
	}
	feedHost := base.Hostname()
	base.User = nil // keep a feed password out of story links
	base = resolve(base, doc.Base)
	hs := src.key == "hs"
	var out []Story
	seen := map[string]bool{}
	for _, it := range doc.Items {
		space := it.XMLName.Space
		link := strings.TrimSpace(it.Link.in(space))
		u, err := resolve(base, it.Base).Parse(link)
		if err != nil || link == "" {
			continue
		}
		link = u.String()
		title, description := it.Title.in(space), it.Description.in(space)
		if src.aggregator {
			title = html.EscapeString(title) // plain text, so <div> is not a tag
		}
		title = cleanText(title)
		if title == "" || !isWebURL(link) || seen[link] {
			continue
		}
		seen[link] = true
		s := Story{
			Title:    title,
			Summary:  cleanText(description),
			Link:     link,
			FeedHost: feedHost,
			Section:  section(link, it.Categories),
			Image:    pickImage(it, description),
			Time:     parseTime(cmp.Or(it.PubDate, it.Date)),
			Paid:     slices.ContainsFunc(it.Categories, isPaidCategory),
		}
		if c := strings.TrimSpace(it.Comments.in(space)); isWebURL(c) {
			s.Comments = c
		}
		if !hs {
			if len(it.Categories) == 0 {
				s.Section = "" // only HS has its sections in the path
			}
			if s.Summary == "Comments" {
				s.Summary = "" // only a link to the discussion
			}
			s.Site = strings.TrimPrefix(cleanText(u.Hostname()), "www.")
		}
		out = append(out, s)
	}
	if len(out) == 0 {
		return nil, errors.New("the feed contained no stories")
	}
	if !src.aggregator {
		sort.SliceStable(out, func(i, j int) bool { return out[i].Time.After(out[j].Time) })
	}
	return out, nil
}

// resolve returns ref as seen from base, or base when ref is empty or broken.
func resolve(base *url.URL, ref string) *url.URL {
	if u, err := base.Parse(strings.TrimSpace(ref)); err == nil && ref != "" {
		return u
	}
	return base
}

func isWebURL(s string) bool {
	u, err := url.Parse(s)
	return err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Hostname() != ""
}

var imgSrc = regexp.MustCompile(`(?i)<img[^>]+src=["']([^"']+)["']`)

func pickImage(it rssItem, description string) string {
	for _, list := range [][]rssMedia{it.Enclosures, it.Media, it.GroupMedia, it.Thumbs} {
		for _, m := range list {
			isImage := strings.HasPrefix(m.Type, "image/") || m.Medium == "image" || (m.Type == "" && m.Medium == "")
			if isImage && isWebURL(m.URL) {
				return m.URL
			}
		}
	}
	if m := imgSrc.FindStringSubmatch(description); m != nil {
		if u := html.UnescapeString(m[1]); isWebURL(u) {
			return u
		}
	}
	return ""
}

func isPaidCategory(c string) bool {
	return strings.EqualFold(cleanText(c), paidCategory)
}

// section prefers the feed's category and falls back to the first part of the
// article path, e.g. hs.fi/politiikka/art-2000....html -> Politiikka.
func section(link string, cats []string) string {
	for _, c := range cats {
		if c = cleanText(c); c != "" && !isPaidCategory(c) {
			return capitalize(c)
		}
	}
	if u, err := url.Parse(link); err == nil {
		parts := strings.Split(strings.Trim(u.Path, "/"), "/")
		if len(parts) > 1 && !strings.HasPrefix(parts[0], "art-") {
			return capitalize(cleanText(strings.ReplaceAll(parts[0], "-", " ")))
		}
	}
	return "Muut"
}

func capitalize(s string) string {
	r := []rune(s)
	if len(r) == 0 {
		return s
	}
	r[0] = unicode.ToUpper(r[0])
	return string(r)
}

// zoneHours has common zone names, because Go knows only the computer's own.
// shortcut: other names count as UTC, add them here when a feed needs one.
var zoneHours = map[string]int{"EST": -5, "EDT": -4, "CST": -6, "CDT": -5, "MST": -7, "MDT": -6, "PST": -8, "PDT": -7,
	"CET": 1, "CEST": 2, "EET": 2, "EEST": 3}

// parseTime reads the dates of RSS and Atom. In RSS the weekday and the seconds
// are optional, and the year can have two digits.
func parseTime(s string) time.Time {
	s = strings.TrimSpace(s)
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t.Local()
	}
	if _, rest, ok := strings.Cut(s, ","); ok {
		s = strings.TrimSpace(rest)
	}
	for _, day := range []string{"2 Jan 2006", "2 Jan 06"} {
		for _, clock := range []string{" 15:04:05", " 15:04"} {
			for _, zone := range []string{" -0700", " MST"} {
				if t, err := time.Parse(day+clock+zone, s); err == nil {
					if name, offset := t.Zone(); offset == 0 {
						t = t.Add(-time.Duration(zoneHours[name]) * time.Hour)
					}
					return t.Local()
				}
			}
		}
	}
	return time.Time{}
}

var tagRe = regexp.MustCompile(`<[^>]*>`)

// cleanText strips HTML and, importantly, control characters, so that nothing
// in the feed can send escape sequences to the terminal.
func cleanText(s string) string {
	s = tagRe.ReplaceAllString(s, " ")
	s = html.UnescapeString(s)
	s = strings.Map(func(r rune) rune {
		switch {
		case unicode.IsSpace(r):
			return ' '
		case r == '\u00ad', unicode.IsControl(r), unicode.Is(unicode.Cf, r), r == unicode.ReplacementChar:
			return -1
		}
		return r
	}, s)
	return strings.Join(strings.Fields(s), " ")
}

var (
	metaRe    = regexp.MustCompile(`(?is)<meta\s[^>]*>`)
	propRe    = regexp.MustCompile(`(?i)(?:property|name)\s*=\s*["']([^"']+)["']`)
	contentRe = regexp.MustCompile(`(?is)content\s*=\s*(?:"([^"]*)"|'([^']*)')`)
)

// pageMeta reads the preview image and summary an article page offers for
// link previews. Used only when the feed item lacks them.
func pageMeta(ctx context.Context, client *http.Client, link string) (image, summary string, err error) {
	body, _, err := httpGet(ctx, client, link, 2<<20)
	if err != nil {
		return "", "", err
	}
	for _, tag := range metaRe.FindAllString(string(body), -1) {
		p, c := propRe.FindStringSubmatch(tag), contentRe.FindStringSubmatch(tag)
		if p == nil || c == nil {
			continue
		}
		val := html.UnescapeString(c[1] + c[2])
		switch strings.ToLower(p[1]) {
		case "og:image":
			if image == "" && isWebURL(val) {
				image = val
			}
		case "og:description":
			if summary == "" {
				summary = cleanText(val)
			}
		}
	}
	return image, summary, nil
}
