# uutiset

Headlines, pictures and summaries from Helsingin Sanomat, Hacker News and Lobsters
in a terminal that supports the Kitty graphics protocol (Ghostty and other libghostty
terminals, kitty, WezTerm). `Enter` opens the full story in your browser.

Pictures are drawn as a screen of light dots on black, not as the original photo.

Press `1`, `2` or `3` to choose the source. The app starts with the one you used last.
Helsingin Sanomat stories for subscribers only are marked `Tilaajille`.

## Your own feeds

Press `s` for settings, then `a`, and type or paste the address of any RSS or Atom feed.
It gets the next number key. Press `d` to remove the selected feed.

The same from the command line, with the address in quotes:

    uutiset -add "https://example.com/feed.xml"
    uutiset -remove 4

You can have up to six. They are saved in `~/Library/Application Support/uutiset/feeds`
(Linux: `~/.config/uutiset/feeds`), one address and name per line, if you want to rename or
reorder them.

## Install

With Go 1.25 or newer (dependencies are bundled, nothing is downloaded):

    go build -o uutiset .
    sudo install uutiset /usr/local/bin/

Without Go, use the ready-made file in `dist/` (`arm64` = Apple silicon, `amd64` = Intel).
It is not notarized, so clear the download flag first:

    xattr -d com.apple.quarantine dist/uutiset-macos-arm64
    sudo install dist/uutiset-macos-arm64 /usr/local/bin/uutiset

## Keys

| Key | Action |
| --- | --- |
| Up/Down, j/k | move |
| Space/b, PgDn/PgUp | page |
| g/G | first/last |
| 1, 2, 3 | Helsingin Sanomat, Hacker News, Lobsters |
| 4 to 9 | your own feeds |
| s | settings: add and remove feeds |
| Tab/Shift-Tab, h/l | change section |
| Enter, o | open in browser |
| c | open the comments (Hacker News, Lobsters and feeds that link to them) |
| r | refresh |
| q | quit |

## Options

    -list            print headlines and exit (Helsingin Sanomat unless -feed is given)
    -images on|off   override image detection (default auto)
    -refresh 10m     refresh interval (default 5m, minimum 1m)
    -feed NAME|URL   start with hs, hn or lobsters, or open another feed once
    -add URL         save an RSS or Atom feed as a source
    -remove N|URL    remove a saved feed

If a story has no picture or summary in the feed, the app reads them from the
article page's link-preview tags. Images do not show inside tmux.
