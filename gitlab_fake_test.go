package main

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// fakeMR is a merge request as GitLab (17.8-ee, gitlab-master) keeps it in a
// project with merge trains, moved by what people and CI do to it (fakeActions)
// and answered the way GitLab's graphql answers (fakeGitLab.graphql).
//
// What it does is what real GitLab was seen doing: testdata/gitlab.jsonl has
// the states seen, and TestFakeGitLabIsGitLab fails for one the fake can't get
// to. Where GitLab wasn't seen, it says so.
type fakeMR struct {
	state                string // opened, merged or closed
	draft, approved      bool
	conflict, unresolved bool
	// unchecked: the target branch moved and nobody has had GitLab work out
	// whether it still merges; until then, that's all detailedMergeStatus says.
	unchecked bool
	// pipeline is its head pipeline's status: RUNNING, SUCCESS, FAILED or
	// CANCELED. Its own, or on the train the train's
	// (refs/merge-requests/<iid>/train), as GitLab has it.
	pipeline string
	// strategy is autoMergeStrategy: "", add_to_merge_train_when_checks_pass
	// (set to join the train once it may), or merge_train (on it, and merged by it).
	strategy string
	// car is its car's status on the train: FRESH (its pipeline running),
	// MERGED (GitLab keeps a merged one's), "" off it.
	car string
}

// fakeActions are what can happen to an MR, by name; each is false when it
// can't happen in that state, and changes nothing then.
var fakeActions = map[string]func(m *fakeMR) bool{
	"push": func(m *fakeMR) bool { return m.push() },
	// Its own pipeline passes or fails. A failed one leaves auto-merge set:
	// retried, it may still pass.
	"pass":    func(m *fakeMR) bool { return m.finish("SUCCESS") },
	"fail":    func(m *fakeMR) bool { return m.finish("FAILED") },
	"approve": func(m *fakeMR) bool { return m.set(&m.approved, true) },
	// Its approval gone, it is off the train.
	"unapprove": func(m *fakeMR) bool { return m.set(&m.approved, false) },
	"draft":     func(m *fakeMR) bool { return m.strategy == "" && m.set(&m.draft, true) },
	"ready":     func(m *fakeMR) bool { return m.set(&m.draft, false) },
	// A thread opened, or all of them resolved.
	"discuss": func(m *fakeMR) bool { return m.set(&m.unresolved, true) },
	"resolve": func(m *fakeMR) bool { return m.set(&m.unresolved, false) },
	// The target branch moves: GitLab hasn't checked again, or has (as a
	// page showing the MR has it do), or the move conflicts with it.
	"targetMoves": func(m *fakeMR) bool { return m.set(&m.unchecked, true) },
	"check":       func(m *fakeMR) bool { return m.set(&m.unchecked, false) },
	"conflict":    func(m *fakeMR) bool { return m.strategy != "merge_train" && m.set(&m.conflict, true) },
	// Conflicts are fixed by pushing a rebase.
	"rebase": func(m *fakeMR) bool {
		if !m.conflict {
			return false
		}
		m.conflict = false
		return m.push()
	},
	// "Set to auto-merge" (not on a draft): it joins the train once it
	// may, which may be now.
	"autoMerge": func(m *fakeMR) bool {
		if m.state != "opened" || m.draft || m.strategy != "" {
			return false
		}
		m.strategy = "add_to_merge_train_when_checks_pass"
		m.join()
		return true
	},
	"cancelAutoMerge": func(m *fakeMR) bool {
		if m.state != "opened" || m.strategy == "" {
			return false
		}
		m.dropOff()
		return true
	},
	// The train's pipeline (the MR merged onto what's ahead of it) passes,
	// and it's merged; or fails, and it's off. ponytail: the failed train
	// pipeline staying its head pipeline is not seen yet.
	"trainPass": func(m *fakeMR) bool {
		if m.state != "opened" || m.car == "" {
			return false
		}
		m.state, m.car, m.pipeline = "merged", "MERGED", "SUCCESS"
		return true
	},
	"trainFail": func(m *fakeMR) bool {
		if m.state != "opened" || m.car == "" {
			return false
		}
		m.dropOff()
		m.pipeline = "FAILED"
		return true
	},
	// "Merge" (immediately, not by the train), once nothing holds it back.
	"merge": func(m *fakeMR) bool {
		if !m.mayMerge() || m.car != "" || m.pipeline != "SUCCESS" {
			return false
		}
		m.state = "merged"
		m.dropOff()
		return true
	},
	"close": func(m *fakeMR) bool {
		if m.state != "opened" {
			return false
		}
		m.state = "closed"
		m.dropOff()
		return true
	},
}

// push is someone pushing: a pipeline of its own starts. On the train, a
// push takes it off. ponytail: approvals kept, as the project is set to;
// reset-on-push is "unapprove" right after.
func (m *fakeMR) push() bool {
	if m.state != "opened" {
		return false
	}
	if m.strategy == "merge_train" {
		m.dropOff()
	}
	m.pipeline = "RUNNING"
	return true
}

// set sets an open one's flag, and has it join the train or leave it.
func (m *fakeMR) set(flag *bool, v bool) bool {
	if m.state != "opened" || *flag == v {
		return false
	}
	*flag = v
	if m.strategy == "merge_train" && !m.mayMerge() {
		m.dropOff()
	}
	m.join()
	return true
}

func (m *fakeMR) finish(status string) bool {
	if m.state != "opened" || m.car != "" || m.pipeline != "RUNNING" {
		return false
	}
	m.pipeline = status
	m.join()
	return true
}

// mayMerge is whether nothing but CI holds it back, as it must be to join.
func (m *fakeMR) mayMerge() bool {
	return m.state == "opened" && m.approved && !m.draft && !m.conflict && !m.unresolved
}

// join puts one set to auto-merge on the train once it may merge and its
// own pipeline passed: then the train's pipeline for it starts, and is its
// head pipeline.
// ponytail: alone on the train; what's ahead of it is not modelled.
func (m *fakeMR) join() {
	if strings.HasPrefix(m.strategy, "add_to_merge_train") && m.mayMerge() && m.pipeline == "SUCCESS" {
		m.strategy, m.car, m.pipeline = "merge_train", "FRESH", "RUNNING"
	}
}

// dropOff takes it off the train, and auto-merge with it; GitLab cancels
// the train's pipeline, its head pipeline. ponytail: the canceled one
// staying its head pipeline is not seen yet.
func (m *fakeMR) dropOff() {
	if m.car == "FRESH" {
		m.pipeline = "CANCELED"
	}
	m.strategy, m.car = "", ""
}

// detailedMergeStatus is the first thing holding it back. The order is
// GitLab's as seen: approval before all else (a draft not approved says
// NOT_APPROVED; CONFLICT and DISCUSSIONS_NOT_RESOLVED were only seen
// approved), and a running pipeline, the train's too, only once nothing
// else holds it.
func (m *fakeMR) detailedMergeStatus() string {
	switch {
	case m.state != "opened":
		return "NOT_OPEN"
	case m.unchecked:
		return "UNCHECKED"
	case !m.approved:
		return "NOT_APPROVED"
	case m.draft:
		return "DRAFT_STATUS"
	case m.conflict:
		return "CONFLICT"
	case m.unresolved:
		return "DISCUSSIONS_NOT_RESOLVED"
	case m.pipeline == "RUNNING":
		return "CI_STILL_RUNNING"
	case m.pipeline == "FAILED": // not seen: always something else first
		return "CI_MUST_PASS"
	}
	return "MERGEABLE"
}

// node is the MR as GitLab's graphql has it, every field the fake knows.
func (m *fakeMR) node() map[string]any {
	n := map[string]any{
		"iid": "7", "title": "t", "webUrl": "https://gitlab.example.com/g/p/-/merge_requests/7",
		"state": m.state, "draft": m.draft, "approved": m.approved,
		"approvedBy":          map[string]any{"nodes": []any{}},
		"detailedMergeStatus": m.detailedMergeStatus(),
		"autoMergeStrategy":   nil, "autoMergeEnabled": m.strategy != "",
		"headPipeline": nil, "mergeTrainCar": nil,
	}
	if m.approved {
		n["approvedBy"] = map[string]any{"nodes": []any{map[string]any{"username": "alice", "name": "Alice", "bot": false}}}
	}
	if m.strategy != "" {
		n["autoMergeStrategy"] = m.strategy
	}
	if m.pipeline != "" {
		n["headPipeline"] = map[string]any{"status": m.pipeline}
	}
	if m.car != "" {
		n["mergeTrainCar"] = map[string]any{"status": m.car, "pipeline": map[string]any{"status": m.pipeline}}
	}
	return n
}

// fakeGitLab is a GitLab with one project, and an MR from branch in it (or none).
type fakeGitLab struct {
	project, branch string
	mr              *fakeMR
}

// graphql answers a query as GitLab does, as far as dowt asks it: the
// project by $project, its MRs from $branch, and of each only the fields the
// query names; one it doesn't know is GitLab's error.
func (g *fakeGitLab) graphql(query string, vars map[string]string) []byte {
	var project any
	if vars["project"] == g.project {
		nodes := []any{}
		if g.mr != nil && vars["branch"] == g.branch {
			nodes = append(nodes, g.mr.node())
		}
		project = map[string]any{"mergeRequests": map[string]any{"nodes": nodes}}
	}
	data, err := pick(map[string]any{"project": project}, selections(query))
	if err != nil {
		data = nil
	}
	resp := map[string]any{"data": data}
	if err != nil {
		resp["errors"] = []any{map[string]any{"message": err.Error()}}
	}
	b, _ := json.Marshal(resp)
	return b
}

// sel is a field a graphql query asks for, and the fields it asks of that.
type sel struct {
	name string
	sub  []sel
}

var gqlToken = regexp.MustCompile(`\$?[_A-Za-z][_0-9A-Za-z]*|[{}()]|"[^"]*"`)

// selections is a query's selection set, from its first "{": field names
// and their nesting, arguments skipped. ponytail: no aliases, fragments or
// directives; dowt's queries have none.
func selections(q string) []sel {
	toks := gqlToken.FindAllString(q, -1)
	i := slices.Index(toks, "{")
	if i < 0 {
		return nil
	}
	var parse func() []sel
	parse = func() []sel { // toks[i] is the "{"
		var s []sel
		for i++; i < len(toks) && toks[i] != "}"; i++ {
			switch toks[i] {
			case "(":
				for i < len(toks) && toks[i] != ")" {
					i++
				}
			case "{":
				s[len(s)-1].sub = parse()
			default:
				s = append(s, sel{name: toks[i]})
			}
		}
		return s
	}
	return parse()
}

// pick is v with only the fields sels names, at every depth.
func pick(v any, sels []sel) (any, error) {
	switch v := v.(type) {
	case nil:
		return nil, nil
	case []any:
		out := []any{}
		for _, e := range v {
			p, err := pick(e, sels)
			if err != nil {
				return nil, err
			}
			out = append(out, p)
		}
		return out, nil
	case map[string]any:
		out := map[string]any{}
		for _, s := range sels {
			f, ok := v[s.name]
			if !ok {
				return nil, fmt.Errorf("Field '%s' doesn't exist", s.name)
			}
			p, err := pick(f, s.sub)
			if err != nil {
				return nil, err
			}
			out[s.name] = p
		}
		return out, nil
	}
	if len(sels) > 0 {
		return nil, fmt.Errorf("Selections can't be made on scalars (%v)", v)
	}
	return v, nil
}
