package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"net"
	"os"
	"strings"
	"testing"
	"time"
)

var update = flag.Bool("update", false, "rewrite testdata/panels.jsonl")

// TestPanels draws a panel in each state it can be in, as the createSurface dense gets, and
// compares them with testdata/panels.jsonl (go test -update rewrites it). dense checks that
// file against its catalog (its macos/A2UICheck/check.sh --dowt, and dowt's CI), so a panel
// dense would refuse is caught before it's merged, on either side.
func TestPanels(t *testing.T) {
	now := time.Now()
	// By Space name. Spaces on a worktree, named after it, have a ✓; the others don't.
	panels := []struct {
		name, dir string
		st        *status
	}{
		{"nodir", "", &status{}},
		{"looking", "/r", &status{}},
		{"none", "/r", &status{branch: "main", at: now, made: 2, note: "made Space x"}},
		{"err", "/r", &status{branch: "main", at: now, err: errors.New("gh: not logged in")}},
		{"open", "/r/.claude/worktrees/open", &status{branch: "b", at: now,
			review: &review{Ref: "#1", URL: "https://x/1", Title: "t", State: "open", Approval: "approved", Approvers: "alice, ci[bot]", CI: "failed"}}},
		{"merged", "/r/.claude/worktrees/merged", &status{branch: "b", at: now, checked: now,
			review: &review{Ref: "!2", URL: "https://x/2", Title: "t", State: "merged", Approvers: "bob"}}},
		{"train", "/r/.claude/worktrees/train", &status{branch: "b", at: now,
			review: &review{Ref: "!3", URL: "https://x/3", Title: "t", State: "open", Approval: "approved", CI: "running", Queued: true}}},
		{"draft", "/r/.claude/worktrees/draft", &status{branch: "b", at: now, checked: now, unsafe: "uncommitted changes", changes: "+12 −3 ?2 *", note: "removing failed",
			review: &review{State: "draft", Approval: "changes", CI: "manual"}}},
	}
	d := newDowt(nil, "")
	d.start = start{Command: "claude", Run: true}
	d.load = loadModel{Head: "CPU: 72% of the machine in use", Rows: []loadRow{{"42%  A · make", "a-1"}, {"20%  B", "b-1"}}, Rest: "10%  everything else"}
	var got bytes.Buffer
	for _, p := range panels {
		sp := space{}
		sp.Spec.WorkingDir = p.dir
		d.spaces[p.name] = sp
		d.status[p.dir] = p.st
		if strings.Contains(p.dir, "/worktrees/") { // not there to ask git about
			worktrees.Store(p.dir, [2]string{"/r", p.dir})
		}
		b, err := json.Marshal(d.create(prefix + p.name))
		if err != nil {
			t.Fatal(err)
		}
		got.Write(append(b, '\n'))
	}
	const file = "testdata/panels.jsonl"
	if *update {
		if err := os.WriteFile(file, got.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, _ := os.ReadFile(file)
	if !bytes.Equal(got.Bytes(), want) {
		t.Errorf("panels differ from %s; check them with dense's check.sh, then go test -update", file)
	}
}

// The +'s command and checkbox are kept for the next dowt.
func TestStartKept(t *testing.T) {
	file := t.TempDir() + "/dowt/start.json"
	if got := loadStart(file); got != (start{Command: "claude"}) {
		t.Errorf("with none kept: %+v", got)
	}
	d := newDowt(nil, "")
	d.startFile = file
	want := start{Command: "codex --yolo", Run: true}
	d.setStart(want)
	if got := loadStart(file); got != want {
		t.Errorf("kept %+v, want %+v", got, want)
	}
}

// A redraw that changes nothing sends nothing: dense checks every component it gets.
func TestRedrawSkipsUnchanged(t *testing.T) {
	d := newDowt(nil, "")
	sp := space{}
	sp.Spec.WorkingDir = "/r"
	d.spaces["a"] = sp
	d.status["/r"] = &status{branch: "main", at: time.Now(), checked: time.Now()} // nothing to ask in the background
	front, back := net.Pipe()
	defer front.Close()
	lines := make(chan string, 10)
	go func() {
		r := bufio.NewScanner(front)
		r.Buffer(nil, 1<<20)
		for r.Scan() {
			lines <- r.Text()
		}
	}()
	s := &session{conn: back}
	d.subscribe(s, prefix+"a")
	<-lines // createSurface
	d.redraw("/r")
	d.update("/r", func(st *status) { st.note = "hi" })
	if l := <-lines; !strings.Contains(l, "updateComponents") || !strings.Contains(l, "hi") {
		t.Fatalf("want the changed panel, got %s", l)
	}
	d.redraw("")
	select {
	case l := <-lines:
		t.Fatalf("unchanged panel sent again: %s", l)
	case <-time.After(100 * time.Millisecond):
	}
}

// A forge's review links are opened at its web_url, and only its.
func TestWebURL(t *testing.T) {
	file := t.TempDir() + "/config.toml"
	if c, err := loadConfig(file); err != nil || c.open("https://g/a") != "https://g/a" {
		t.Fatalf("with no config: %v", err)
	}
	os.WriteFile(file, []byte(`
[forge."gitlab.example.com"]
web_url = "http://127.0.0.1:7777"
[forge."git.example.com"]
web_url = "http://review/sub/"
`), 0o644)
	c, err := loadConfig(file)
	if err != nil {
		t.Fatal(err)
	}
	for u, want := range map[string]string{
		"https://gitlab.example.com/g/p/-/merge_requests/1#note_2": "http://127.0.0.1:7777/g/p/-/merge_requests/1#note_2",
		"https://git.example.com/g/p/-/merge_requests/3":           "http://review/sub/g/p/-/merge_requests/3",
		"https://github.com/o/r/pull/4":                            "https://github.com/o/r/pull/4",
	} {
		if got := c.open(u); got != want {
			t.Errorf("open(%s) = %s, want %s", u, got, want)
		}
	}
	d := &dowt{cfg: c, cfgFile: file}
	os.WriteFile(file, []byte("[forge.\"g\"]\nweb_url = \"127.0.0.1:7777\"\n"), 0o644)
	if _, err := loadConfig(file); err == nil {
		t.Error("a web_url with no scheme is taken")
	}
	if d.reloadConfig(); d.cfg.open("https://g/a") != "https://g/a" {
		t.Error("a broken config replaced the one in use")
	}
	os.WriteFile(file, []byte("[forge.\"g\"]\nweb_url = \"http://r\"\n"), 0o644)
	if d.reloadConfig(); d.cfg.open("https://g/a") != "http://r/a" {
		t.Error("an edited config isn't reloaded")
	}
}
