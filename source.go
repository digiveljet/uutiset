package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/mattn/go-runewidth"
)

type source struct {
	key, name, url string
	// aggregator feeds link to other sites, and their order is the ranking.
	aggregator bool
}

var builtinSources = []source{
	{"hs", "Helsingin Sanomat", "https://www.hs.fi/rss/tuoreimmat.xml", false},
	{"hn", "Hacker News", "https://news.ycombinator.com/rss", true},
	{"lobsters", "Lobsters", "https://lobste.rs/rss", true},
}

// Sources are chosen with the keys 1 to 9.
const maxSources = 9

// loadSources returns the built-in sources followed by the user's own feeds. On
// an error it still returns the built-in ones.
func loadSources() ([]source, error) {
	all := slices.Clone(builtinSources)
	b, err := readConfig("feeds")
	for _, line := range strings.Split(string(b), "\n") {
		if addr := feedAddress(line); addr != "" {
			_, name, _ := strings.Cut(line, addr)
			all = append(all, ownSource(addr, name))
		}
	}
	if errors.Is(err, os.ErrNotExist) {
		err = nil
	}
	return all, err
}

// feedAddress returns the address a line of the feeds file starts with. People
// edit that file, so lines without one are skipped here but never deleted.
func feedAddress(line string) string {
	if f := strings.Fields(line); len(f) > 0 && isWebURL(f[0]) {
		return f[0]
	}
	return ""
}

func ownSource(addr, name string) source {
	if name = cleanText(name); name == "" {
		u, _ := url.Parse(addr)
		name = cleanText(u.Hostname())
	}
	return source{key: addr, name: runewidth.Truncate(name, 24, "…"), url: addr}
}

// addFeed saves a feed after checking that it can be read. It returns the new
// source and its number.
func addFeed(ctx context.Context, addr string) (added source, number int, err error) {
	defer guard(&err)
	all, err := loadSources()
	if err != nil {
		return source{}, 0, err
	}
	addr = strings.TrimSpace(addr)
	if !strings.Contains(addr, "://") {
		addr = "https://" + addr
	}
	if !isWebURL(addr) || strings.ContainsAny(addr, " \t\r\n") {
		return source{}, 0, errors.New("this is not a web address")
	}
	for i, s := range all {
		if s.url == addr {
			return source{}, 0, fmt.Errorf("%s is already source %d", s.name, i+1)
		}
	}
	if len(all) >= maxSources {
		return source{}, 0, fmt.Errorf("there are already %d sources; remove one first", maxSources)
	}
	body, _, err := httpGet(ctx, httpClient, addr, 10<<20)
	if err != nil {
		return source{}, 0, err
	}
	if _, err := parseFeed(body, source{url: addr}); err != nil {
		if bytes.Contains(bytes.ToLower(body), []byte("<html")) {
			err = errors.New("this is a normal web page, not an RSS or Atom feed")
		}
		return source{}, 0, err
	}
	doc, err := decodeFeed(body)
	if err != nil {
		return source{}, 0, err
	}
	old, err := readConfig("feeds")
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return source{}, 0, err
	}
	text := string(old)
	if text != "" && !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	if err := writeConfig("feeds", text+addr+" "+doc.title()+"\n"); err != nil {
		return source{}, 0, err
	}
	return ownSource(addr, doc.title()), len(all) + 1, nil
}

// removeFeed deletes one of the user's own feeds, given its number or address.
func removeFeed(which string) (string, error) {
	all, err := loadSources()
	if err != nil {
		return "", err
	}
	for i, s := range all {
		if s.url != which && strconv.Itoa(i+1) != which {
			continue
		}
		if i < len(builtinSources) {
			return "", fmt.Errorf("%s is built in and cannot be removed", s.name)
		}
		old, err := readConfig("feeds")
		if err != nil {
			return "", err
		}
		lines := slices.DeleteFunc(strings.Split(string(old), "\n"), func(l string) bool { return feedAddress(l) == s.url })
		if err := writeConfig("feeds", strings.Join(lines, "\n")); err != nil {
			return "", err
		}
		return "Removed " + s.name + ".", nil
	}
	return "", fmt.Errorf("no source %q; use its number or address", which)
}

// pickSource returns the sources to offer and the index of the chosen one. An
// address that is not among them is added to the end, for this run only.
func pickSource(all []source, feed string) ([]source, int, error) {
	for i, s := range all {
		if feed == s.key || feed == s.url {
			return all, i, nil
		}
	}
	if !isWebURL(feed) {
		return nil, 0, errors.New("-feed must be hs, hn, lobsters or a web address")
	}
	s := ownSource(feed, "")
	s.key = "" // not remembered
	return append(all, s), len(all), nil
}

// savedSource is the key of the source used last, or hs.
func savedSource(all []source) string {
	b, _ := readConfig("source")
	key := strings.TrimSpace(string(b))
	if key != "" && slices.ContainsFunc(all, func(s source) bool { return s.key == key }) {
		return key
	}
	return "hs"
}

// configDir also takes over the folder from when the app was called hsnews. If
// that folder cannot be moved, it stays in use.
func configDir() (string, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(base, "uutiset")
	if _, err := os.Lstat(dir); errors.Is(err, os.ErrNotExist) {
		old := filepath.Join(base, "hsnews")
		if err := os.Rename(old, dir); err != nil && !errors.Is(err, os.ErrNotExist) {
			return old, nil
		}
	}
	return dir, nil
}

func readConfig(name string) ([]byte, error) {
	dir, err := configDir()
	if err != nil {
		return nil, err
	}
	return os.ReadFile(filepath.Join(dir, name))
}

// writeConfig replaces a file in one step, so that a failed write loses
// nothing. Only the user can read it, because feed addresses can hold keys.
func writeConfig(name, text string) error {
	dir, err := configDir()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	path := filepath.Join(dir, name)
	if target, err := filepath.EvalSymlinks(path); err == nil {
		path = target
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), name+".*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.WriteString(text)
	if err := errors.Join(err, tmp.Close()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
