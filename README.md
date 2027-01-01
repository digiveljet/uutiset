# uutiset

**News in your terminal, with pictures.** Read Hacker News, Lobsters, Helsingin Sanomat and
your own feeds without leaving the keyboard. Photos are redrawn as a screen of light dots,
like an old newspaper print.

![uutiset showing headlines from NASA on the left, and a satellite photo drawn in dots with its summary on the right](docs/screenshot.png)

*Uutiset* is Finnish for "news".

## Install

On a Mac with Apple silicon:

    curl -L https://github.com/digiveljet/uutiset/releases/latest/download/uutiset-macos-arm64.tar.gz | tar xz uutiset
    sudo mkdir -p /usr/local/bin && sudo install uutiset /usr/local/bin/
    uutiset

On a Mac with Intel, use `uutiset-macos-amd64.tar.gz`. The app is not notarized by Apple, so
macOS blocks it if you download it with a browser. The command above avoids that.

Or with [Go](https://go.dev/dl/) 1.25 or newer, which builds the newest code on `main`:

    go install github.com/digiveljet/uutiset@latest
    ~/go/bin/uutiset

It also builds for Linux, but is not tested there.

Pictures need a terminal with the Kitty graphics protocol, such as
[Ghostty](https://ghostty.org), [kitty](https://sw.kovidgoyal.net/kitty/) or
[WezTerm](https://wezterm.org). In other terminals, and inside tmux, you get the text
without pictures.

## What it does

- **Shows the story before you open it.** The picture and summary of the selected headline
  are next to the list, or below it in a narrow window.
- **Takes any feed.** Add up to six RSS or Atom feeds, and switch between all your sources
  with the number keys.
- **Keeps your place.** News refreshes every five minutes without moving you, and the app
  starts with the source you used last.
- **Opens the discussion.** One key opens the comments on Hacker News or Lobsters.
- **Works in scripts.** `-list` prints the headlines as plain text.
- **Stays private.** There is no account. The app only contacts the feeds you read and the
  sites of the stories you select.

## Add your own feeds

Press `s` for settings, then `a`, and paste the address of an RSS or Atom feed. It gets the
next number key. Press `d` to remove the selected feed.

Or use the command line, with the address in quotes:

    uutiset -add "https://www.nasa.gov/feed/"
    uutiset -remove 4

To rename or reorder your feeds, edit the file they are saved in. It has one address and
name per line:

- macOS: `~/Library/Application Support/uutiset/feeds`
- Linux: `~/.config/uutiset/feeds`

## Keys

| Key | Action |
| --- | --- |
| `↑` `↓` or `k` `j` | move |
| `Space` `b` or `PgDn` `PgUp` | next or previous page |
| `g` `G` | first or last story |
| `1` `2` `3` | Helsingin Sanomat, Hacker News, Lobsters |
| `4` to `9` | your own feeds |
| `Tab` `Shift-Tab` or `l` `h` | next or previous section |
| `Enter` or `o` | open the story in your browser |
| `c` | open the comments, if the feed links to them |
| `s` | settings: add and remove feeds |
| `r` | refresh now |
| `q` | quit |

## Options

| Option | What it does |
| --- | --- |
| `-feed NAME` or `-feed URL` | start with `hs`, `hn` or `lobsters`, or open another feed once |
| `-list` | print the headlines and exit; Helsingin Sanomat unless `-feed` is given |
| `-images on` or `-images off` | turn pictures on or off if automatic detection gets it wrong |
| `-refresh 10m` | how often to refresh; the default is `5m` and the minimum `1m` |
| `-add URL` | save a feed |
| `-remove N` or `-remove URL` | remove a saved feed |

For example, the top three stories on Hacker News:

    uutiset -list -feed hn | head -6

## Good to know

- If a feed has no picture or summary, the app looks for them on the story's own page. Some
  sites offer none, or block this.
- Helsingin Sanomat stories for subscribers only are marked `Tilaajille`.
- Text from feeds is cleaned, so it cannot send hidden commands to your terminal.

## Contributing

Bug reports and pull requests are welcome. The app is a small Go program without a UI
framework:

    git clone https://github.com/digiveljet/uutiset
    cd uutiset
    go test .
    go build -o uutiset .

[AGENTS.md](AGENTS.md) explains the code, the checks to run and the rules to keep, for people
as well as coding agents. [FEATURES.md](FEATURES.md) lists everything the app does.

## License

[MIT](LICENSE). The licenses of the libraries it uses are in
[THIRD_PARTY.txt](THIRD_PARTY.txt).

uutiset is not connected to Helsingin Sanomat, Hacker News, Lobsters or NASA. It only reads
their public feeds. The satellite photo in the screenshot is from NASA Earth Observatory.
