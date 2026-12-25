package main

import (
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestHeaviest(t *testing.T) {
	for _, c := range []struct {
		spaces map[string]float64
		busy   float64
		want   string
	}{
		{map[string]float64{"a": 90, "b": 10}, 100, "a"},
		{map[string]float64{"a": 45, "b": 42, "c": 3}, 95, "a b"},
		{map[string]float64{"a": 5, "b": 4}, 90, ""}, // it's something else
		{map[string]float64{"a": 0}, 0, ""},
	} {
		if got := strings.Join(slices.Sorted(maps.Keys(heaviest(c.spaces, c.busy))), " "); got != c.want {
			t.Errorf("heaviest(%v, %v) = %q, want %q", c.spaces, c.busy, got, c.want)
		}
	}
	if isHot(false, 49, 50) || !isHot(false, 50, 50) || !isHot(true, 40, 50) || isHot(true, 30, 50) {
		t.Error("isHot: on from 50, off under 35")
	}
}

func TestOwners(t *testing.T) {
	parent := map[int]int{1: 0, 10: 1, 11: 10, 12: 11, 20: 12, 21: 20, 30: 1, 40: 41, 41: 40}
	got := owners(parent, map[int]string{11: "outer", 20: "inner"})
	if want := map[int]string{11: "outer", 12: "outer", 20: "inner", 21: "inner"}; !maps.Equal(got, want) {
		t.Errorf("owners = %v, want %v", got, want)
	}
}

func TestParseIostat(t *testing.T) {
	got, err := parseIostat("      cpu    load average\n us sy id   1m   5m   15m\n  9  8 83  5.26 4.50 6.68\n 50 11 39  5.26 4.50 6.68\n")
	if err != nil || got != 61 {
		t.Errorf("got %v, %v; want 61", got, err)
	}
	if _, err := parseIostat("nope"); err == nil {
		t.Error("nonsense is taken")
	}
}

// A child that has ended still counts, for its parent: a build is all such.
func TestCPUTicksCountsEndedChildren(t *testing.T) {
	before, err := cpuTicks(os.Getpid())
	if err != nil {
		t.Skip(err) // not macOS
	}
	cmd := exec.Command("sh", "-c", "i=0; while [ $i -lt 200000 ]; do i=$((i+1)); done")
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	after, _ := cpuTicks(os.Getpid())
	child := cmd.ProcessState.UserTime() + cmd.ProcessState.SystemTime()
	if got, want := percent(after-before), 100*child.Seconds()/loadEvery/float64(runtime.NumCPU()); got < want*0.95 {
		t.Errorf("counted %.4f%%, the child alone used %.4f%%", got, want)
	}
}

// The 🔥 goes on the Space to blame, beside its other badges, and off the one
// that isn't any more; the sheet lists the tabs, the top one first.
func TestShowLoad(t *testing.T) {
	var patches []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPatch:
			b, _ := io.ReadAll(r.Body)
			patches = append(patches, r.URL.Path+" "+string(b))
			w.Write([]byte("{}"))
		case r.URL.Path == "/spaces":
			w.Write([]byte(`{"items":[
				{"metadata":{"name":"a","resourceVersion":"1"},"spec":{"title":"A","badges":[{"text":"☐"}]}},
				{"metadata":{"name":"b","resourceVersion":"2"},"spec":{"badges":[{"text":"🔥"},{"text":"✓"}]}}]}`))
		default:
			w.Write([]byte(`{"items":[
				{"metadata":{"name":"tb"},"spec":{"space":"b","terminal":{"den":"db"}}},
				{"metadata":{"name":"ta"},"spec":{"space":"a","terminal":{"den":"da"}}},
				{"metadata":{"name":"idle"},"spec":{"space":"a","terminal":{"den":"di"}}}]}`))
		}
	}))
	t.Cleanup(srv.Close)
	d := newDowt(&dennet{api: srv.URL + "/", c: srv.Client()}, "")
	var dens []den
	json.Unmarshal([]byte(`[{"metadata":{"name":"da"},"status":{"title":"make"}}]`), &dens)
	if err := d.showLoad(dens, map[string]float64{"da": 70, "db": 8, "di": 0.1}, 90, true); err != nil {
		t.Fatal(err)
	}
	if want := []string{
		`/spaces/a {"metadata":{"resourceVersion":"1"},"spec":{"badges":[{"text":"🔥"},{"text":"☐"}]}}`,
		`/spaces/b {"metadata":{"resourceVersion":"2"},"spec":{"badges":[{"text":"✓"}]}}`,
	}; !slices.Equal(patches, want) {
		t.Errorf("patches =\n%s\nwant\n%s", strings.Join(patches, "\n"), strings.Join(want, "\n"))
	}
	if want := []loadRow{{"70%  A · make", "ta"}, {"8%  b", "tb"}}; !slices.Equal(d.load.Rows, want) || d.load.Rest != "12%  everything else" {
		t.Errorf("sheet = %+v", d.load)
	}
}
