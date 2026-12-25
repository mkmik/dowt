package main

import (
	"cmp"
	"errors"
	"fmt"
	"log"
	"maps"
	"net/http"
	"os/exec"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

const (
	// loadEvery is how long each measure of the CPU lasts, in seconds. One
	// costs some 50 ms of one core, most of it ps, with 1800 processes: too
	// little to be worth measuring only when the machine is busy.
	loadEvery = 10
	// busyPercent is how much of all the cores has to be in use for the Spaces
	// using most of it to get heatBadge, unless the config says otherwise.
	busyPercent = 50
	heatBadge   = "🔥"
	// loadRows is how many tabs the CPU sheet lists at most.
	loadRows = 8
)

// loadModel is what the CPU sheet shows, in every panel's data model at /load.
type loadModel struct {
	Head string    `json:"head"`
	Rows []loadRow `json:"rows"`
	Rest string    `json:"rest"`
}

type loadRow struct {
	Text    string `json:"text"`
	Surface string `json:"surface"`
}

// loadLoop measures, for good, how much CPU each terminal uses, puts
// heatBadge on the Spaces to blame while the machine is busy, and keeps the
// CPU sheet's list. Measures are averaged, each counting as much as all before
// it, so a burst of a few seconds isn't a 🔥 and one doesn't flicker.
func (d *dowt) loadLoop() {
	var raw, busy float64 // as last measured, and averaged
	var hot bool
	share := map[string]float64{} // by den, in % of all the cores, as busy
	var last map[string]uint64
	for {
		dens, err := list[den](d.dn, "dens")
		var now map[string]uint64
		if err == nil {
			now, err = denCPU(dens)
		}
		if err != nil {
			log.Print(err)
			last = nil
			time.Sleep(loadEvery * time.Second)
			continue
		}
		if last != nil {
			for name := range now {
				// Capped: a process read as gone before its parent got its time
				// makes the next measure count its whole life.
				used := 0.0
				if now[name] > last[name] {
					used = min(percent(now[name]-last[name]), raw)
				}
				share[name] = (share[name] + used) / 2
			}
			maps.DeleteFunc(share, func(name string, _ float64) bool { _, ok := now[name]; return !ok })
			hot = isHot(hot, busy, d.busyPercent())
			if err := d.showLoad(dens, share, busy, hot); err != nil {
				log.Print(err)
			}
		}
		last = now
		if raw, err = machineBusy(); err != nil {
			log.Print(err)
			last = nil
			time.Sleep(time.Minute)
			continue
		}
		busy = (busy + raw) / 2
	}
}

func (d *dowt) busyPercent() float64 {
	d.mu.Lock()
	defer d.mu.Unlock()
	return cmp.Or(d.cfg.BusyPercent, busyPercent)
}

// isHot is whether the machine is busy: from limit up, and then until well
// under it, so it doesn't come and go around the limit.
func isHot(was bool, busy, limit float64) bool {
	if was {
		limit *= 0.7
	}
	return busy >= limit
}

// heaviest is the Spaces to blame for the load: those using at least half of
// what the top one does, so 45 and 42 are both, and 90 and 10 only the first;
// and at least 15% of what's in use, so nobody is when it's all something
// else, such as a browser or a VM.
func heaviest(spaces map[string]float64, busy float64) map[string]bool {
	top := 0.0
	for _, v := range spaces {
		top = max(top, v)
	}
	heavy := map[string]bool{}
	for name, v := range spaces {
		if v > 0 && v >= top/2 && v >= busy*0.15 {
			heavy[name] = true
		}
	}
	return heavy
}

// showLoad puts what was measured on the Spaces and in the CPU sheet. It looks
// at the badges as they are each time, so a write that failed, or a 🔥 left by
// a dowt that stopped, is put right by the next one.
func (d *dowt) showLoad(dens []den, share map[string]float64, busy float64, hot bool) error {
	surfaces, err := list[surface](d.dn, "surfaces")
	if err != nil {
		return err
	}
	spaces, err := list[badgedSpace](d.dn, "spaces")
	if err != nil {
		return err
	}
	titles := map[string]string{}
	for _, sp := range spaces {
		titles[sp.Metadata.Name] = cmp.Or(sp.Spec.Title, sp.Metadata.Name)
	}
	denTitles := map[string]string{}
	for _, dn := range dens {
		denTitles[dn.Metadata.Name] = dn.Status.Title
	}

	type tab struct {
		row  loadRow
		used float64
	}
	var tabs []tab
	bySpace := map[string]float64{}
	seen := map[string]bool{} // dens two tabs show count once
	for _, s := range surfaces {
		if s.Spec.Terminal == nil || seen[s.Spec.Terminal.Den] {
			continue
		}
		name := s.Spec.Terminal.Den
		seen[name] = true
		used := share[name]
		bySpace[s.Spec.Space] += used
		if used < 0.5 { // reads as 0%
			continue
		}
		text := fmt.Sprintf("%.0f%%  %s", used, cmp.Or(titles[s.Spec.Space], s.Spec.Space))
		if t := denTitles[name]; t != "" {
			text += " · " + t
		}
		tabs = append(tabs, tab{loadRow{text, s.Metadata.Name}, used})
	}
	slices.SortFunc(tabs, func(a, b tab) int {
		return cmp.Or(cmp.Compare(b.used, a.used), strings.Compare(a.row.Surface, b.row.Surface))
	})
	m := loadModel{Head: fmt.Sprintf("CPU: %.0f%% of the machine in use", busy), Rows: []loadRow{}}
	rest := busy
	for _, t := range tabs[:min(len(tabs), loadRows)] {
		m.Rows = append(m.Rows, t.row)
		rest -= t.used
	}
	m.Rest = fmt.Sprintf("%.0f%%  everything else", max(rest, 0))
	d.setLoad(m)

	var heavy map[string]bool
	if hot {
		heavy = heaviest(bySpace, busy)
	}
	for _, sp := range spaces {
		d.heat(sp, heavy[sp.Metadata.Name])
	}
	return nil
}

// setLoad puts m in every panel's CPU sheet, by the data model: the panel's
// components stay as they are, so dense needn't check them again.
func (d *dowt) setLoad(m loadModel) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if reflect.DeepEqual(d.load, m) {
		return
	}
	d.load = m
	for sess, names := range d.subs {
		for name := range names {
			sess.send(map[string]any{"version": "1.0", "updateDataModel": map[string]any{"surfaceId": name, "path": "/load", "value": m}})
		}
	}
}

// showTab is a click in the CPU sheet of the panel surface: the window clicked
// in shows tab, and the sheet closes, as its id changes.
func (d *dowt) showTab(surface, tab string) {
	d.show(surface, map[string]string{"surface": tab})
	d.mu.Lock()
	d.jumps++
	d.mu.Unlock()
	d.redraw("")
}

// loadSheet is the flame: a click opens the sheet of the tabs using most CPU.
// Call with d.mu held.
func (d *dowt) loadSheet() (string, []any) {
	id := fmt.Sprintf("load%d", d.jumps)
	bound := func(path string) map[string]any { return map[string]any{"@path": path} }
	return id, []any{
		map[string]any{"id": id, "component": "Modal", "trigger": "load_mark", "content": "load_sheet"},
		tool("load_mark", "flame", "", "CPU: which tabs use the most", ""),
		map[string]any{"id": "load_sheet", "component": "Column", "children": []string{"load_head", "load_rows", "load_rest"}},
		map[string]any{"id": "load_head", "component": "Text", "text": bound("/load/head")},
		map[string]any{"id": "load_rows", "component": "Column", "children": map[string]any{"path": "/load/rows", "componentId": "load_row"}},
		map[string]any{"id": "load_row", "component": "Button", "variant": "borderless", "child": "load_text",
			"action": map[string]any{"event": map[string]any{"name": "showTab", "context": map[string]any{"surface": bound("surface")}}}},
		map[string]any{"id": "load_text", "component": "Text", "text": bound("text")},
		map[string]any{"id": "load_rest", "component": "Text", "text": bound("/load/rest"), "variant": "caption"},
	}
}

// heat puts heatBadge on sp, or takes it off, and writes nothing when it is so already.
func (d *dowt) heat(sp badgedSpace, on bool) {
	isHeat := func(b badge) bool { return b.Text == heatBadge }
	if on = on && !sp.Spec.Archived; on == slices.ContainsFunc(sp.Spec.Badges, isHeat) {
		return
	}
	badges := slices.DeleteFunc(slices.Clone(sp.Spec.Badges), isHeat)
	if on {
		badges = slices.Insert(badges, 0, badge{Text: heatBadge})
	}
	err := d.dn.do(http.MethodPatch, "spaces/"+sp.Metadata.Name, map[string]any{
		"metadata": map[string]any{"resourceVersion": sp.Metadata.ResourceVersion},
		"spec":     map[string]any{"badges": badges},
	}, nil)
	if err != nil && !isCode(err, http.StatusConflict) && !isCode(err, http.StatusNotFound) {
		log.Print(err)
	}
}

// machineBusy waits loadEvery, and is how much of all the cores was in use
// meanwhile, in percent. From iostat, as only the kernel knows it all: the
// processes there now don't add up to it, for those that ended meanwhile.
func machineBusy() (float64, error) {
	out, err := exec.Command("iostat", "-n", "0", "-w", strconv.Itoa(loadEvery), "-c", "2").Output()
	if err != nil {
		return 0, fmt.Errorf("iostat: %w", err)
	}
	return parseIostat(string(out))
}

// parseIostat is 100 less the idle column ("us sy id …") of the last line; the
// one before it is the average since boot.
func parseIostat(out string) (float64, error) {
	lines := strings.Split(strings.TrimSpace(out), "\n")
	f := strings.Fields(lines[len(lines)-1])
	if len(lines) < 4 || len(f) < 3 {
		return 0, fmt.Errorf("iostat: can't read %q", out)
	}
	idle, err := strconv.ParseFloat(f[2], 64)
	return 100 - idle, err
}

// denCPU is the CPU time used so far by everything under each running Den, by
// the Den's name, in the kernel's ticks.
func denCPU(dens []den) (map[string]uint64, error) {
	out, err := exec.Command("ps", "-axo", "pid=,ppid=").Output()
	if err != nil {
		return nil, fmt.Errorf("ps: %w", err)
	}
	parent := map[int]int{}
	for line := range strings.Lines(string(out)) {
		var pid, ppid int
		if _, err := fmt.Sscan(line, &pid, &ppid); err == nil {
			parent[pid] = ppid
		}
	}
	byPID := map[int]string{}
	used := map[string]uint64{}
	for _, d := range dens {
		if d.Status.Phase == "Running" && d.Status.PID > 0 {
			byPID[d.Status.PID] = d.Metadata.Name
			used[d.Metadata.Name] = 0
		}
	}
	for pid, name := range owners(parent, byPID) {
		if t, err := cpuTicks(pid); err == nil {
			used[name] += t
		} else if !errors.Is(err, syscall.ESRCH) && !errors.Is(err, syscall.EPERM) { // ended since, or root's
			return nil, fmt.Errorf("CPU time of process %d: %w", pid, err)
		}
	}
	return used, nil
}

// owners is the Den each process runs under, for those that do: the nearest
// above it in parent, by pid, that dens names.
//
// ponytail: a program that leaves its parent (a daemon) is nobody's, and
// counts as "everything else"; go by its working directory if that matters.
func owners(parent map[int]int, dens map[int]string) map[int]string {
	own := map[int]string{}
	for pid := range parent {
		// Bounded: pids reused while ps ran could make a loop.
		for p, n := pid, 0; p > 1 && n < 100; p, n = parent[p], n+1 {
			if name, ok := dens[p]; ok {
				own[pid] = name
				break
			}
		}
	}
	return own
}

// cpuTicks is the CPU time of a process and of its children that ended, and
// theirs, in ticks. The children matter most: a build is thousands of
// compilers, each gone before the next measure, and ps doesn't count them (its
// -S, which says it does, doesn't on macOS). This is libproc's
// proc_pid_rusage(pid, RUSAGE_INFO_V2), without cgo.
func cpuTicks(pid int) (uint64, error) {
	const (
		sysProcInfo   = 336
		callPIDRusage = 9
		rusageInfoV2  = 2
	)
	// rusage_info_v2: a uuid (2 words), user, system, 8 others, the
	// children's user and system, and 6 more.
	var info [20]uint64
	_, _, e := syscall.Syscall6(sysProcInfo, callPIDRusage, uintptr(pid), rusageInfoV2, 0, uintptr(unsafe.Pointer(&info)), 0)
	if e != 0 {
		return 0, e
	}
	return info[2] + info[3] + info[12] + info[13], nil
}

// percent is ticks used within loadEvery, in % of all the cores.
func percent(ticks uint64) float64 {
	ns := float64(ticks)
	if runtime.GOARCH == "arm64" {
		ns *= 125.0 / 3 // Apple silicon's clock is 24 MHz; Intel's ticks are ns
	}
	return 100 * ns / float64(loadEvery*time.Second) / float64(runtime.NumCPU())
}
