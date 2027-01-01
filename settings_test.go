package main

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func press(a *app, keys ...string) {
	for _, k := range keys {
		a.key(k)
	}
}

func TestManageSourcesInSettings(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", "")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/feed" {
			http.NotFound(w, r)
			return
		}
		io.WriteString(w, `<rss><channel><title>Blog</title><item><title>t</title><link>x</link></item></channel></rss>`)
	}))
	defer srv.Close()
	a := &app{sources: builtinSources, tabs: []string{"All"}, addCh: make(chan addResult, 1), w: 80, h: 24}

	press(a, "s", "a")
	press(a, strings.Split(srv.URL+"/feedq", "")...)
	press(a, "enter")
	a.gotAdd(<-a.addCh)
	if !a.set.failed || len(a.sources) != 3 {
		t.Fatalf("missing page accepted: %+v", a.set)
	}
	press(a, "a", "\x7f", "enter") // the address is kept for correcting
	if !a.set.busy {
		t.Fatal("not checking")
	}
	a.gotAdd(<-a.addCh)
	if a.set.failed || len(a.sources) != 4 || a.set.sel != 3 || a.src != 0 || a.sources[3].name != "Blog" {
		t.Fatalf("%+v %+v", a.set, a.sources)
	}

	press(a, "d", "n")
	if len(a.sources) != 4 {
		t.Fatal("removed without a yes")
	}
	press(a, "paste-start", "d", "y", "q", "enter", "paste-end")
	if len(a.sources) != 4 || !a.set.open || a.set.confirm {
		t.Fatal("pasted text worked as keys")
	}
	press(a, "d", "y")
	if len(a.sources) != 3 || a.set.sel != 2 {
		t.Fatalf("not removed: %+v", a.sources)
	}
	press(a, "d", "y")
	if len(a.sources) != 3 || !a.set.failed {
		t.Fatal("built-in source removed")
	}
	press(a, "esc")
	if a.set.open || !a.key("esc") {
		t.Error("esc must only close the settings")
	}
}

func TestKeysArrivingInPieces(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	keys := make(chan string, 32)
	go readKeys(r, keys)
	for _, part := range []string{"\x1b", "[B", "\x1b[200~ab", "\x1b", "[201~", "\x1b"} {
		w.WriteString(part)
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(100 * time.Millisecond)
	w.Close()
	var got []string
	for k := range keys {
		got = append(got, k)
	}
	if s := strings.Join(got, " "); s != "down paste-start a b paste-end esc" {
		t.Errorf("got %q", s)
	}
}

func TestMissedPasteEndDoesNotLockTheKeyboard(t *testing.T) {
	a := &app{sources: builtinSources, tabs: []string{"All"}}
	press(a, "paste-start", "q", "esc", "s")
	if !a.set.open {
		t.Error("keys still ignored after esc")
	}
	press(a, "paste-start")
	if a.key("ctrl-c") {
		t.Error("ctrl-c ignored during a paste")
	}
}

func TestAddResults(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", "")
	a := &app{sources: builtinSources, tabs: []string{"All"}, set: settings{busy: true, input: "x"}}
	a.gotAdd(addResult{err: errors.New("server answered 404")})
	if !strings.Contains(a.status, "404") {
		t.Error("error lost while settings are closed")
	}
	press(a, "s", "a")
	if a.set.input != "x" {
		t.Error("address lost")
	}
	press(a, "esc")
	a.set.sel = 7 // the list became shorter while the feed was checked
	a.gotAdd(addResult{added: source{url: "https://gone.example/feed"}})
	press(a, "d")
	if got := shownAddress("https://me:secret@a.example/feed?token=abc&section=1"); got != "https://a.example/feed?…" {
		t.Errorf("shown address %q", got)
	}
}

func TestPasteAddress(t *testing.T) {
	a := &app{sources: builtinSources, tabs: []string{"All"}}
	press(a, "s", "a", "paste-start", "h", "s", "q", "enter", "é"[:1], "é"[1:], "paste-end")
	if a.set.input != "hsqé" || !a.set.typing {
		t.Errorf("%+v", a.set)
	}
	press(a, "\x7f")
	if a.set.input != "hsq" {
		t.Errorf("backspace: %q", a.set.input)
	}
}
