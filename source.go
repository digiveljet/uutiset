package main

import (
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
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

// pickSource returns the sources to offer and the index of the chosen one.
// An address that is not built in is added to the end.
func pickSource(feed string) ([]source, int, error) {
	for i, s := range builtinSources {
		if feed == s.key || feed == s.url {
			return builtinSources, i, nil
		}
	}
	if !isWebURL(feed) {
		return nil, 0, errors.New("-feed must be hs, hn, lobsters or a web address")
	}
	u, _ := url.Parse(feed)
	all := append([]source{}, builtinSources...)
	return append(all, source{name: cleanText(u.Hostname()), url: feed}), len(all), nil
}

func sourceFile() (string, error) {
	dir, err := os.UserConfigDir()
	return filepath.Join(dir, "hsnews", "source"), err
}

// savedSource is the key of the source used last, or hs.
func savedSource() string {
	if path, err := sourceFile(); err == nil {
		if b, err := os.ReadFile(path); err == nil {
			key := strings.TrimSpace(string(b))
			for _, s := range builtinSources {
				if s.key == key {
					return key
				}
			}
		}
	}
	return "hs"
}

func saveSource(key string) error {
	path, err := sourceFile()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(key+"\n"), 0o644)
}
