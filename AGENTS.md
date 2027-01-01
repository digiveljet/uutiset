# uutiset

Terminal news reader in Go: one `main` package, no TUI framework. `README.md` covers
install, keys and options. `FEATURES.md` lists what the app does.

## Commands

    gofmt -l *.go        # must print nothing
    go vet . && go test .
    go build -o uutiset .
    go run golang.org/x/vuln/cmd/govulncheck@latest .   # after changing dependencies

Release binaries go in `dist/`, which git ignores. Releases are annotated tags on `main`
named `YEAR.MONTH.ITERATION`. `-trimpath` keeps local folder names out of the files:

    CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build -trimpath -ldflags="-s -w" -o dist/uutiset-macos-arm64 .
    CGO_ENABLED=0 GOOS=darwin GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o dist/uutiset-macos-amd64 .

After pushing the tag, pack each file and publish both on GitHub. Keep the archive names: the
README links to them. The licenses must go with the files:

    for a in arm64 amd64; do
      mkdir -p dist/$a && install dist/uutiset-macos-$a dist/$a/uutiset && cp LICENSE THIRD_PARTY.txt dist/$a/
      COPYFILE_DISABLE=1 tar --no-xattrs --uid 0 --gid 0 --uname root --gname wheel \
        -czf dist/uutiset-macos-$a.tar.gz -C dist/$a uutiset LICENSE THIRD_PARTY.txt
    done
    gh release create TAG dist/uutiset-macos-*.tar.gz --verify-tag --title "uutiset TAG" --notes "..."

## Files

- `main.go`: flags, event loop, app state, keys, drawing
- `feed.go`: HTTP, RSS parsing, text cleaning, link previews
- `source.go`: built-in sources, the user's own feeds and the remembered choice
- `settings.go`: the settings screen
- `graphics.go`: image decoding and the Kitty graphics protocol
- `THIRD_PARTY.txt`: licenses of the dependencies, to go with release binaries. After
  changing a dependency run `go mod tidy` and write it again:

      go list -deps -f '{{with .Module}}{{if not .Main}}{{.Path}} {{.Dir}}{{end}}{{end}}' . |
        sort -u | while read -r name dir; do echo "==== $name"; cat "$dir"/LICENSE*; done > THIRD_PARTY.txt

## Rules the code depends on

- Only the event loop in `run` touches `app`. Goroutines send results over channels.
- A goroutine that handles downloaded data needs `defer guard(&err)`. A panic there ends
  the program without restoring the terminal.
- Text from the network goes through `cleanText` before it is drawn. This keeps escape
  sequences out of the terminal.
- Previews use the client from `previewClient`. Strangers submit links to aggregators, so
  only HS and addresses on the feed's own host may reach the local network.
- People edit the `feeds` file by hand. Add or remove single lines, never rewrite it from
  the parsed list.
- Pasted text arrives between `paste-start` and `paste-end` and must never work as keys.
- A feed result counts only if its `req` is the latest one.
- Pictures are sent at their exact pixel size. Letting the terminal scale the dots causes
  moire.
- Keep slow work such as image encoding out of `draw`, or cache it.

## Adding a source

Add it to `builtinSources` in `source.go`. Set `aggregator` when the feed links to other
sites: it keeps the feed's order and shows the linked site. The user's own feeds come after
the built-in ones, so a new source moves their number keys. Also update the `-feed` help and
error texts, `README.md` and `FEATURES.md`.

## Testing the interface

Browser tools cannot show this app. Run it in a real terminal, and set `HOME` to a
temporary folder so the test does not change the remembered source. Check narrow (80
columns) and wide (90 or more) layouts, and that quitting restores the terminal.

## Git

`main` is the base branch. There is no `develop`. The remote is on GitHub.
