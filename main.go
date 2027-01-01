// uutiset is a terminal reader for Helsingin Sanomat, Hacker News and Lobsters.
package main

import (
	"context"
	"flag"
	"fmt"
	"image"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"runtime/debug"
	"strings"
	"syscall"
	"time"

	"github.com/mattn/go-runewidth"
	"golang.org/x/sys/unix"
	"golang.org/x/term"
)

const (
	reset  = "\x1b[0m"
	bold   = "\x1b[1m"
	dim    = "\x1b[2m"
	accent = "\x1b[36m"
	red    = "\x1b[31m"
	invert = "\x1b[7m"
)

type feedResult struct {
	req     int
	stories []Story
	err     error
}

type imageResult struct {
	link, summary string
	img           image.Image
	err           error
}

// picture is the load state for one story; img is nil when there is none.
type picture struct {
	img     image.Image
	loading bool
	failed  bool

	seq     string // encoded for the size in seqSize
	seqSize [4]float64
}

// sequence caches placeImage, which is slow enough to make scrolling stutter.
func (p *picture) sequence(cols, rows int, cellW, cellH float64) (string, error) {
	size := [4]float64{float64(cols), float64(rows), cellW, cellH}
	if p.seq != "" && p.seqSize == size {
		return p.seq, nil
	}
	seq, err := placeImage(p.img, cols, rows, cellW, cellH)
	if err == nil {
		p.seq, p.seqSize = seq, size
	}
	return seq, err
}

type app struct {
	sources []source
	src     int
	all     []Story
	view    []Story
	tabs    []string // "All" followed by sections
	tab     int
	sel     int
	top     int
	read    map[string]bool
	pics    map[string]*picture

	w, h         int
	cellW, cellH float64
	graphics     bool
	drawnImage   string // identifies what is on screen, "" = nothing

	loading bool
	req     int // number of the latest feed request
	updated time.Time
	status  string

	set     settings
	wipe    bool // clear the screen before the next frame
	pasting bool

	addCh   chan addResult
	feedCh  chan feedResult
	imageCh chan imageResult
}

func main() {
	feedURL := flag.String("feed", "", "hs, hn, lobsters or the address of an RSS or Atom feed (default: the one used last; hs with -list)")
	add := flag.String("add", "", "save an RSS or Atom feed address as a source and exit")
	remove := flag.String("remove", "", "remove a saved source, given its number or address, and exit")
	list := flag.Bool("list", false, "print the headlines and exit")
	images := flag.String("images", "auto", "show images: auto, on or off")
	every := flag.Duration("refresh", 5*time.Minute, "how often to refresh (minimum 1m)")
	flag.Parse()

	if *images != "auto" && *images != "on" && *images != "off" {
		fail("-images must be auto, on or off")
	}
	if *add != "" || *remove != "" {
		msg, err := "", error(nil)
		if *add != "" {
			var s source
			var number int
			s, number, err = addFeed(context.Background(), *add)
			msg = fmt.Sprintf("Added %s. Press %d in uutiset to read it.", s.name, number)
		} else {
			msg, err = removeFeed(*remove)
		}
		if err != nil {
			fail(err.Error())
		}
		fmt.Println(msg)
		return
	}
	sources, err := loadSources()
	if err != nil {
		if *feedURL == "" && !*list {
			// Starting with HS instead would forget the remembered feed.
			fail(fmt.Sprintf("could not read your own feeds (%v). Use -feed hs to start without them", err))
		}
		fmt.Fprintln(os.Stderr, "uutiset: your own feeds are not available:", err)
	}
	if *feedURL == "" {
		*feedURL = "hs"
		if !*list {
			*feedURL = savedSource(sources)
		}
	}
	sources, src, err := pickSource(sources, *feedURL)
	if err != nil {
		fail(err.Error())
	}
	if *list {
		stories, err := fetchFeed(context.Background(), sources[src])
		if err != nil {
			fail(err.Error())
		}
		for _, s := range stories {
			fmt.Printf("%s  %s\n    %s · %s\n", stamp(s.Time), s.Title, s.label(), s.Link)
		}
		return
	}
	if !term.IsTerminal(int(os.Stdin.Fd())) || !term.IsTerminal(int(os.Stdout.Fd())) {
		fail("run uutiset in a terminal, or use -list for plain output")
	}
	if err := run(sources, src, *images, max(*every, time.Minute)); err != nil {
		fail(err.Error())
	}
}

func fail(msg string) {
	fmt.Fprintln(os.Stderr, "uutiset:", cleanText(msg))
	os.Exit(1)
}

func run(sources []source, src int, images string, every time.Duration) error {
	fd := int(os.Stdin.Fd())
	old, err := term.MakeRaw(fd)
	if err != nil {
		return err
	}
	// Alternate screen, hidden cursor, no line wrap, marked pastes.
	os.Stdout.WriteString("\x1b[?1049h\x1b[?25l\x1b[?7l\x1b[?2004h")
	defer func() {
		os.Stdout.WriteString(deleteImage + reset + "\x1b[?2004l\x1b[?7h\x1b[?25h\x1b[?1049l")
		term.Restore(fd, old)
	}()

	a := &app{
		sources: sources,
		src:     src,
		tabs:    []string{"All"},
		read:    map[string]bool{},
		pics:    map[string]*picture{},
		addCh:   make(chan addResult, 1),
		feedCh:  make(chan feedResult, 1),
		imageCh: make(chan imageResult, 8),
	}
	a.graphics = images == "on"
	if images == "auto" {
		os.Stdout.WriteString(graphicsQuery)
	}
	a.measure()
	a.refresh()
	a.rememberSource()

	keys := make(chan string, 32)
	go readKeys(os.Stdin, keys)
	sigs := make(chan os.Signal, 4)
	signal.Notify(sigs, syscall.SIGWINCH, syscall.SIGTERM, syscall.SIGHUP)
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	// Wait briefly before loading a picture, so holding an arrow key does not
	// download one for every story passed.
	settle := time.NewTimer(time.Hour)
	defer settle.Stop()

	a.draw()
	for {
		before := a.current()
		select {
		case k, ok := <-keys:
			if !ok || !a.key(k) {
				return nil
			}
		case s := <-sigs:
			if s != syscall.SIGWINCH {
				return nil
			}
			a.measure()
			os.Stdout.WriteString(deleteImage + "\x1b[2J")
			a.drawnImage = ""
		case <-ticker.C:
			a.refresh()
		case r := <-a.feedCh:
			a.gotFeed(r)
		case r := <-a.addCh:
			a.gotAdd(r)
		case r := <-a.imageCh:
			a.gotImage(r)
		case <-settle.C:
			a.loadPicture()
		}
		if a.current() != before {
			settle.Reset(120 * time.Millisecond)
		}
		a.draw()
	}
}

func (a *app) measure() {
	a.w, a.h, a.cellW, a.cellH = 80, 24, defaultCellW, defaultCellH
	ws, err := unix.IoctlGetWinsize(int(os.Stdout.Fd()), unix.TIOCGWINSZ)
	if err != nil || ws.Col == 0 || ws.Row == 0 {
		return
	}
	a.w, a.h = int(ws.Col), int(ws.Row)
	if ws.Xpixel > 0 && ws.Ypixel > 0 {
		a.cellW = float64(ws.Xpixel) / float64(ws.Col)
		a.cellH = float64(ws.Ypixel) / float64(ws.Row)
	}
}

// ---- data ----

func (a *app) refresh() {
	if a.loading {
		return
	}
	a.loading = true
	a.req++
	req, src := a.req, a.sources[a.src]
	go func() {
		s, err := fetchFeed(context.Background(), src)
		a.feedCh <- feedResult{req, s, err}
	}()
}

func (a *app) switchSource(i int) {
	if i == a.src || i >= len(a.sources) {
		return
	}
	a.src = i
	a.all, a.view, a.tabs, a.tab, a.sel, a.top = nil, nil, []string{"All"}, 0, 0, 0
	a.pics = map[string]*picture{} // their summaries went with a.all
	a.status, a.updated, a.loading = "", time.Time{}, false
	a.refresh()
	a.rememberSource()
}

func (a *app) rememberSource() {
	if key := a.sources[a.src].key; key != "" {
		if err := writeConfig("source", key+"\n"); err != nil {
			a.status = "could not remember the source: " + cleanText(err.Error())
		}
	}
}

func (a *app) gotFeed(r feedResult) {
	if r.req != a.req {
		return // the source was switched while this was loading
	}
	a.loading = false
	if r.err != nil {
		a.status = cleanText(r.err.Error())
		return
	}
	a.status, a.updated = "", time.Now()

	// Keep the chosen section, and summaries found on article pages.
	tabName := a.tabs[a.tab]
	summaries := map[string]string{}
	for _, s := range a.all {
		summaries[s.Link] = s.Summary
	}
	a.all = r.stories
	a.tabs, a.tab = []string{"All"}, 0
	known := map[string]bool{}
	live := map[string]bool{}
	for i := range a.all {
		s := &a.all[i]
		live[s.Link] = true
		if s.Summary == "" {
			s.Summary = summaries[s.Link]
		}
		if s.Section != "" && !known[s.Section] {
			known[s.Section] = true
			a.tabs = append(a.tabs, s.Section)
		}
	}
	for link := range a.pics {
		if !live[link] {
			delete(a.pics, link)
		}
	}
	for i, t := range a.tabs {
		if t == tabName {
			a.tab = i
		}
	}
	a.filter()
}

// filter rebuilds the visible list and stays on the same story if it can.
func (a *app) filter() {
	link := a.current()
	a.view = nil
	for _, s := range a.all {
		if a.tab == 0 || s.Section == a.tabs[a.tab] {
			a.view = append(a.view, s)
		}
	}
	a.sel, a.top = 0, 0
	for i, s := range a.view {
		if s.Link == link {
			a.sel = i
		}
	}
}

func (a *app) current() string {
	if a.sel < len(a.view) {
		return a.view[a.sel].Link
	}
	return ""
}

func (a *app) loadPicture() {
	if a.sel >= len(a.view) {
		return
	}
	s := a.view[a.sel]
	if a.pics[s.Link] != nil || (!a.graphics && s.Summary != "") {
		return
	}
	// Keep memory bounded: drop finished pictures once there are many.
	if len(a.pics) > 40 {
		for link, p := range a.pics {
			if !p.loading {
				delete(a.pics, link)
			}
		}
	}
	a.pics[s.Link] = &picture{loading: true}
	graphics, src := a.graphics, a.sources[a.src]
	go func() { a.imageCh <- fetchPicture(src, s, graphics) }()
}

func fetchPicture(from source, s Story, graphics bool) (res imageResult) {
	res.link = s.Link
	defer guard(&res.err)
	client := previewClient(from, s)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	src := s.Image
	if src == "" || s.Summary == "" {
		img, summary, err := pageMeta(ctx, client, s.Link)
		res.summary, res.err = summary, err
		if src == "" {
			src = img
		}
	}
	if src != "" && graphics {
		var raw []byte
		if raw, _, res.err = httpGet(ctx, client, src, 20<<20); res.err == nil {
			res.img, res.err = decodeImage(raw)
			debug.FreeOSMemory() // Go is slow to return what a large photo took
		}
	}
	return res
}

func (a *app) gotImage(r imageResult) {
	if p := a.pics[r.link]; p != nil {
		p.loading, p.img, p.failed = false, r.img, r.err != nil
	}
	if r.summary == "" {
		return
	}
	for _, list := range [][]Story{a.all, a.view} {
		for i := range list {
			if list[i].Link == r.link && list[i].Summary == "" {
				list[i].Summary = r.summary
			}
		}
	}
}

// ---- input ----

func (a *app) key(k string) bool {
	switch {
	case k == "paste-start" || k == "paste-end":
		a.pasting = k == "paste-start"
		return true
	case k == "ctrl-c":
		return false
	case a.pasting && k == "esc": // a paste holds no Esc, so its end was missed
		a.pasting = false
		return true
	case a.pasting && (!a.set.typing || len(k) != 1):
		return true // pasted text must not work as keys
	case k == "graphics-ok": // can arrive on any screen
	case a.set.open:
		a.settingsKey(k)
		return true
	}
	page := max(1, a.layout().listH/2)
	switch k {
	case "q":
		return false
	case "j", "down":
		a.move(1)
	case "k", "up":
		a.move(-1)
	case " ", "pgdn":
		a.move(page)
	case "b", "pgup":
		a.move(-page)
	case "g", "home":
		a.move(-len(a.view))
	case "G", "end":
		a.move(len(a.view))
	case "tab", "l", "right":
		a.tab = (a.tab + 1) % len(a.tabs)
		a.filter()
	case "shift-tab", "h", "left":
		a.tab = (a.tab + len(a.tabs) - 1) % len(a.tabs)
		a.filter()
	case "s":
		a.toggleSettings()
	case "r":
		a.refresh()
		if p := a.pics[a.current()]; p != nil && p.failed {
			delete(a.pics, a.current())
			a.loadPicture()
		}
	case "enter", "o":
		if link := a.current(); link != "" {
			a.open(link)
		}
	case "c":
		if a.sel < len(a.view) && a.view[a.sel].Comments != "" {
			a.open(a.view[a.sel].Comments)
		}
	case "1", "2", "3", "4", "5", "6", "7", "8", "9":
		a.switchSource(int(k[0] - '1'))
	case "graphics-ok":
		if !a.graphics {
			a.graphics = true
			// Forget anything loaded before images were known to work.
			for link, p := range a.pics {
				if !p.loading && p.img == nil {
					delete(a.pics, link)
				}
			}
			a.loadPicture()
		}
	}
	return true
}

func (a *app) move(n int) {
	a.sel = max(0, min(a.sel+n, len(a.view)-1))
}

// open shows a page of the current story and marks the story as read.
func (a *app) open(link string) {
	if err := openBrowser(link); err != nil {
		a.status = "could not open the browser: " + cleanText(err.Error())
		return
	}
	a.read[a.current()] = true
}

func openBrowser(link string) error {
	name := "xdg-open"
	if runtime.GOOS == "darwin" {
		name = "open"
	}
	cmd := exec.Command(name, link)
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait()
	return nil
}

// readKeys turns raw terminal input into key names. Escape sequences can arrive
// in pieces, so a lone ESC counts as the Esc key only when nothing follows it.
func readKeys(f *os.File, out chan<- string) {
	defer close(out)
	chunks := make(chan []byte)
	go func() {
		defer close(chunks)
		for {
			buf := make([]byte, 1024)
			n, err := f.Read(buf)
			if err != nil {
				return
			}
			chunks <- buf[:n]
		}
	}()
	var pending []byte
	for {
		var escKey <-chan time.Time
		if string(pending) == "\x1b" {
			escKey = time.After(50 * time.Millisecond)
		}
		select {
		case chunk, ok := <-chunks:
			if !ok {
				return
			}
			pending = append(pending, chunk...)
		case <-escKey:
			pending = nil
			out <- "esc"
		}
		for len(pending) > 0 {
			k, used := parseKey(pending)
			if used == 0 {
				break // wait for the rest of the sequence
			}
			pending = pending[used:]
			if k != "" {
				out <- k
			}
		}
		if len(pending) > 4096 {
			pending = nil
		}
	}
}

func parseKey(b []byte) (string, int) {
	switch b[0] {
	case 3:
		return "ctrl-c", 1
	case '\t':
		return "tab", 1
	case '\r', '\n':
		return "enter", 1
	case 0x1b:
	default:
		return string(b[:1]), 1
	}
	if len(b) == 1 {
		return "", 0
	}
	switch b[1] {
	case '[', 'O':
		for i := 2; i < len(b); i++ {
			if b[i] < 0x40 || b[i] > 0x7e {
				continue
			}
			names := map[string]string{
				"A": "up", "B": "down", "C": "right", "D": "left",
				"H": "home", "F": "end", "Z": "shift-tab",
				"5~": "pgup", "6~": "pgdn", "1~": "home", "4~": "end",
				"200~": "paste-start", "201~": "paste-end",
			}
			return names[string(b[2:i+1])], i + 1
		}
		return "", 0
	case '_': // graphics reply, ends with ESC \
		end := strings.Index(string(b), "\x1b\\")
		if end < 0 {
			return "", 0
		}
		if strings.HasPrefix(string(b[2:end]), fmt.Sprintf("Gi=%d;OK", queryID)) {
			return "graphics-ok", end + 2
		}
		return "", end + 2
	case 0x1b:
		return "esc", 1
	}
	return "", 2
}

// ---- drawing ----

type layout struct {
	wide                       bool
	listW, listH               int
	paneX, paneY, paneW, paneH int // zero-based
}

// The top two rows are header and sections, the last row is the help line.
func (a *app) layout() layout {
	body := max(1, a.h-4)
	if a.w >= 90 {
		lw := min(a.w*45/100, 70)
		return layout{true, lw, body, lw + 3, 3, a.w - lw - 5, body}
	}
	lh := body
	if body >= 14 {
		lh = body * 2 / 5
	}
	return layout{false, a.w, lh, 1, 3 + lh + 1, a.w - 2, body - lh - 1}
}

func (a *app) draw() {
	l := a.layout()
	var sb strings.Builder
	sb.WriteString("\x1b[?2026h") // draw the frame in one go
	put := func(x, y int, s string) { fmt.Fprintf(&sb, "\x1b[%d;%dH%s", y+1, x+1, s) }
	if a.wipe {
		sb.WriteString(deleteImage + "\x1b[2J")
		a.wipe, a.drawnImage = false, ""
	}
	if a.set.open {
		a.drawSettings(put)
		sb.WriteString("\x1b[?2026l")
		os.Stdout.WriteString(sb.String())
		return
	}

	// Header
	right := "loading…"
	if !a.loading {
		right = ""
		if !a.updated.IsZero() {
			right = "updated " + a.updated.Format("15:04")
		}
	}
	rw := runewidth.StringWidth(right)
	put(0, 0, a.sourceLine(max(0, a.w-rw-1))+dim+right+" "+reset)
	put(0, 1, strip(a.tabs, a.tab, a.w, invert, accent))
	put(0, 2, pad("", a.w))

	// List: two rows per story
	visible := max(1, l.listH/2)
	if a.sel < a.top {
		a.top = a.sel
	}
	if a.sel >= a.top+visible {
		a.top = a.sel - visible + 1
	}
	a.top = max(0, min(a.top, len(a.view)-visible))
	for row := 0; row < l.listH; row++ {
		i, line := a.top+row/2, pad("", l.listW)
		if row/2 < visible && i < len(a.view) {
			s := a.view[i]
			if row%2 == 0 {
				style := ""
				mark := "  "
				if a.read[s.Link] {
					style = dim
				}
				if i == a.sel {
					style, mark = bold+invert, "▌ "
				}
				line = style + pad(mark+s.Title, l.listW) + reset
			} else {
				line = dim + pad("  "+stamp(s.Time)+" · "+s.label(), l.listW) + reset
			}
		}
		put(0, 3+row, line)
		if l.wide {
			put(l.listW, 3+row, " "+dim+"│"+reset+" ")
		}
	}
	if len(a.view) == 0 {
		msg := "Fetching the latest news…"
		if !a.loading {
			msg = "No stories. Press r to try again."
		}
		put(2, 4, pad(msg, max(1, l.listW-2)))
	}
	if !l.wide && l.paneH > 0 {
		put(0, 3+l.listH, dim+strings.Repeat("─", a.w)+reset)
	}

	a.drawStory(&sb, put, l)

	// Help or error
	help := fmt.Sprintf(" ⇥ section  1-%d source  s settings  ⏎ open  r refresh  q quit", min(len(a.sources), maxSources))
	if a.sel < len(a.view) && a.view[a.sel].Comments != "" {
		help = strings.Replace(help, "⏎ open", "⏎ open  c comments", 1)
	}
	if a.status != "" {
		put(0, a.h-1, red+pad(" "+a.status, a.w)+reset)
	} else {
		put(0, a.h-1, dim+pad(help, a.w)+reset)
	}
	sb.WriteString("\x1b[?2026l")
	os.Stdout.WriteString(sb.String())
}

// drawStory fills the preview pane: picture, title, details, summary.
func (a *app) drawStory(sb *strings.Builder, put func(int, int, string), l layout) {
	if l.paneH < 1 || l.paneW < 10 {
		a.clearImage(sb)
		return
	}
	lines := make([]string, l.paneH)
	imgKey, imgCols, imgRows := "", 0, 0
	var pic *picture

	if a.sel < len(a.view) {
		s := a.view[a.sel]
		y := 0
		if p := a.pics[s.Link]; p != nil && a.graphics && l.paneH >= 10 {
			if p.img != nil {
				pic = p
				imgCols, imgRows = fitCells(p.img, l.paneW, l.paneH*55/100, a.cellW, a.cellH)
				imgKey = fmt.Sprintf("%s|%d|%d|%d|%d", s.Link, l.paneX, l.paneY, imgCols, imgRows)
				y = imgRows + 1
			} else if p.loading {
				lines[0], y = dim+pad("loading image…", l.paneW)+reset, 2
			} else if p.failed {
				lines[0], y = dim+pad("image unavailable", l.paneW)+reset, 2
			}
		}
		add := func(style, text string) {
			for _, t := range wrap(text, l.paneW) {
				if y < len(lines) {
					lines[y] = style + pad(t, l.paneW) + reset
					y++
				}
			}
		}
		add(bold, s.Title)
		add(accent, s.label()+" · "+stamp(s.Time))
		y++
		add("", s.Summary)
	}
	if imgKey != a.drawnImage {
		a.clearImage(sb)
	}
	for i, t := range lines {
		if t == "" {
			t = pad("", l.paneW)
		}
		put(l.paneX, l.paneY+i, t)
	}
	if imgKey != "" && imgKey != a.drawnImage {
		if seq, err := pic.sequence(imgCols, imgRows, a.cellW, a.cellH); err == nil {
			put(l.paneX, l.paneY, seq)
			a.drawnImage = imgKey
		}
	}
}

func (a *app) clearImage(sb *strings.Builder) {
	if a.drawnImage != "" {
		sb.WriteString(deleteImage)
		a.drawnImage = ""
	}
}

// sourceLine lists the sources with their number keys.
func (a *app) sourceLine(w int) string {
	var names []string
	for i, s := range a.sources {
		names = append(names, fmt.Sprintf("%d %s", i+1, s.name))
	}
	return strip(names, a.src, w, bold, dim)
}

// strip shows labels in a row of w cells, starting late enough that the chosen
// one fits.
func strip(labels []string, chosen, w int, on, off string) string {
	start := 0
	for used, i := 0, chosen; i >= 0; i-- {
		used += runewidth.StringWidth(labels[i]) + 2
		if used > w {
			break
		}
		start = i
	}
	if runewidth.StringWidth(labels[chosen])+2 > w {
		return on + pad(" "+labels[chosen], w) + reset
	}
	var sb strings.Builder
	used := 0
	for i := start; i < len(labels); i++ {
		t := " " + labels[i] + " "
		n := runewidth.StringWidth(t)
		if used+n > w {
			break
		}
		style := off
		if i == chosen {
			style = on
		}
		sb.WriteString(style + t + reset)
		used += n
	}
	return sb.String() + strings.Repeat(" ", max(0, w-used))
}

func stamp(t time.Time) string {
	if t.IsZero() {
		return "--:--"
	}
	now := time.Now()
	if t.YearDay() == now.YearDay() && t.Year() == now.Year() {
		return t.Format("15:04")
	}
	return t.Format("2.1. 15:04")
}

// pad cuts or fills s to exactly w cells.
func pad(s string, w int) string {
	return runewidth.FillRight(runewidth.Truncate(s, w, "…"), w)
}

func wrap(s string, w int) []string {
	var out []string
	line, used := "", 0
	for _, word := range strings.Fields(s) {
		for {
			n := runewidth.StringWidth(word)
			if used > 0 && used+1+n <= w {
				line, used = line+" "+word, used+1+n
				break
			}
			if used > 0 {
				out, line, used = append(out, line), "", 0
			}
			if n <= w {
				line, used = word, n
				break
			}
			head := runewidth.Truncate(word, w, "")
			if head == "" {
				return out
			}
			out, word = append(out, head), word[len(head):]
		}
	}
	if used > 0 {
		out = append(out, line)
	}
	return out
}
