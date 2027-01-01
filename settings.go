package main

import (
	"context"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/mattn/go-runewidth"
)

// settings is the screen where the user manages sources.
type settings struct {
	open    bool
	sel     int
	typing  bool // entering the address of a new feed
	input   string
	confirm bool // asking before removing the selected feed
	busy    bool // checking a new feed
	msg     string
	failed  bool // msg is an error
}

type addResult struct {
	added source
	err   error
}

func (a *app) toggleSettings() {
	a.set = settings{open: !a.set.open, sel: a.src, busy: a.set.busy, input: a.set.input}
	a.wipe = true
}

func (a *app) settingsKey(k string) {
	s := &a.set
	switch {
	case s.typing:
		a.inputKey(k)
		return
	case s.confirm:
		s.confirm = false
		if k == "y" {
			a.removeSelected()
		}
		return
	}
	s.msg = ""
	switch k {
	case "j", "down":
		s.sel = min(s.sel+1, len(a.sources)-1)
	case "k", "up":
		s.sel = max(s.sel-1, 0)
	case "enter":
		a.readSource(s.sel)
	case "1", "2", "3", "4", "5", "6", "7", "8", "9":
		if i := int(k[0] - '1'); i < len(a.sources) {
			a.readSource(i)
		}
	case "a":
		s.typing = !s.busy
	case "d":
		switch {
		case s.busy:
		case s.sel < len(builtinSources):
			s.say(a.sources[s.sel].name+" is built in and cannot be removed.", true)
		case a.sources[s.sel].key == "":
			s.say(a.sources[s.sel].name+" is open for now only, so there is nothing to remove.", true)
		default:
			s.confirm = true
		}
	case "esc", "s", "q":
		a.toggleSettings()
	}
}

func (a *app) inputKey(k string) {
	s := &a.set
	switch k {
	case "esc":
		s.typing, s.input = false, ""
	case "\x7f", "\b":
		_, n := utf8.DecodeLastRuneInString(s.input)
		s.input = s.input[:len(s.input)-n]
	case "\x15": // ctrl-u
		s.input = ""
	case "enter":
		s.typing = false
		addr := strings.TrimSpace(s.input)
		if addr == "" {
			return
		}
		s.busy = true
		s.say("Checking the feed…", false)
		go func() {
			added, _, err := addFeed(context.Background(), addr)
			a.addCh <- addResult{added, err}
		}()
	default:
		if len(k) == 1 && k[0] >= ' ' && len(s.input) < 2000 {
			s.input += k
		}
	}
}

func (a *app) gotAdd(r addResult) {
	a.set.busy = false
	if r.err != nil {
		// The address stays in the input, so that it can be corrected.
		a.set.say(r.err.Error(), true)
		if !a.set.open {
			a.status = "the feed was not added: " + a.set.msg
		}
		return
	}
	a.set.input = ""
	if err := a.reloadSources(a.sources[a.src].url); err != nil {
		a.set.say(err.Error(), true)
		return
	}
	a.set.sel = min(a.set.sel, len(a.sources)-1)
	a.rememberSource() // the feed that is open may have just been saved
	// The file may have changed meanwhile, so look the feed up again.
	if i := slices.IndexFunc(a.sources, func(s source) bool { return s.url == r.added.url }); i >= 0 {
		a.set.sel = i
		a.set.say(fmt.Sprintf("Added %s as source %d.", r.added.name, i+1), false)
	}
}

func (a *app) removeSelected() {
	gone, current := a.sources[a.set.sel], a.sources[a.src].url
	if _, err := removeFeed(gone.url); err != nil {
		a.set.say(err.Error(), true)
		return
	}
	if gone.url == current {
		a.switchSource(0)
		current = a.sources[0].url
	}
	if err := a.reloadSources(current); err != nil {
		a.set.say(err.Error(), true)
		return
	}
	a.set.sel = min(a.set.sel, len(a.sources)-1)
	a.set.say("Removed "+gone.name+".", false)
}

// reloadSources reads the saved feeds again and stays on the current source.
func (a *app) reloadSources(current string) error {
	all, err := loadSources()
	if err != nil {
		return err
	}
	all, src, err := pickSource(all, current)
	if err != nil {
		return err
	}
	a.sources, a.src = all, src
	return nil
}

func (a *app) readSource(i int) {
	a.toggleSettings()
	a.switchSource(i)
}

// shownAddress hides the parts of an address that can hold a password or a key.
func shownAddress(addr string) string {
	u, err := url.Parse(addr)
	if err != nil {
		return ""
	}
	u.User = nil
	if u.RawQuery != "" {
		u.RawQuery = "…"
	}
	return u.String()
}

func (s *settings) say(msg string, failed bool) {
	s.msg, s.failed = cleanText(msg), failed
}

func (a *app) drawSettings(put func(int, int, string)) {
	s := &a.set
	lines := []string{bold + pad(" Settings · Sources", a.w) + reset, ""}
	for i, src := range a.sources {
		style, mark := "", "  "
		if i == s.sel {
			style, mark = bold+invert, "▌ "
		}
		name := pad(fmt.Sprintf("%s%d  %s", mark, i+1, src.name), min(32, a.w))
		lines = append(lines, style+name+reset+dim+pad("  "+shownAddress(src.url), max(0, a.w-32))+reset)
	}
	lines = append(lines, "")

	help := " ↑↓ move  ⏎ read  a add a feed  d remove  esc back"
	switch {
	case s.typing:
		label := " Feed address: "
		room := max(1, a.w-runewidth.StringWidth(label)-2)
		text := strings.ToValidUTF8(s.input, "")
		if over := runewidth.StringWidth(text) - room; over > 0 {
			text = runewidth.TruncateLeft(text, over+1, "…")
		}
		lines = append(lines, pad(label+text+"█", a.w))
		help = " Type or paste the address of an RSS or Atom feed.  ⏎ add  esc cancel"
	case s.confirm:
		lines = append(lines, bold+pad(" Remove "+a.sources[s.sel].name+"?", a.w)+reset)
		help = " y remove  any other key keep"
	case s.failed:
		for _, t := range wrap(s.msg, max(1, a.w-2)) {
			lines = append(lines, red+pad(" "+t, a.w)+reset)
		}
	default:
		lines = append(lines, pad(" "+s.msg, a.w))
	}
	// On a very low window the end matters most: the input and the answer.
	if over := len(lines) - (a.h - 1); over > 0 {
		lines = lines[over:]
	}
	for y := 0; y < a.h-1; y++ {
		line := pad("", a.w)
		if y < len(lines) && lines[y] != "" {
			line = lines[y]
		}
		put(0, y, line)
	}
	put(0, a.h-1, dim+pad(help, a.w)+reset)
}
