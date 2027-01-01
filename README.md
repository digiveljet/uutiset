# hsnews

Helsingin Sanomat headlines, pictures and summaries in a terminal that supports
the Kitty graphics protocol (Ghostty and other libghostty terminals, kitty, WezTerm).
`Enter` opens the full story in your browser.

## Install

With Go 1.21 or newer (dependencies are bundled, nothing is downloaded):

    go build -o hsnews .
    sudo install hsnews /usr/local/bin/

Without Go, use the ready-made file in `dist/` (`arm64` = Apple silicon, `amd64` = Intel).
It is not notarized, so clear the download flag first:

    xattr -d com.apple.quarantine dist/hsnews-macos-arm64
    sudo install dist/hsnews-macos-arm64 /usr/local/bin/hsnews

## Keys

| Key | Action |
| --- | --- |
| Up/Down, j/k | move |
| Space/b, PgDn/PgUp | page |
| g/G | first/last |
| Tab/Shift-Tab, h/l | change section |
| Enter, o | open in browser |
| r | refresh |
| q | quit |

## Options

    -list            print headlines and exit
    -images on|off   override image detection (default auto)
    -refresh 10m     refresh interval (default 5m, minimum 1m)
    -feed URL        use another RSS feed

If a story has no picture or summary in the feed, the app reads them from the
article page's link-preview tags. Images do not show inside tmux.
