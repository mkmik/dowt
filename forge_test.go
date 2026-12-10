package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestParseRemote(t *testing.T) {
	for in, want := range map[string][2]string{
		"git@github.com:mkmik/dowt.git":                        {"github.com", "mkmik/dowt"},
		"https://github.com/mkmik/dowt":                        {"github.com", "mkmik/dowt"},
		"ssh://git@gitlab.example.com:12051/a/b/c.git":         {"gitlab.example.com", "a/b/c"},
		"https://oauth2:tok@gitlab.example.com/group/proj.git": {"gitlab.example.com", "group/proj"},
		"": {"", ""},
	} {
		if h, p := parseRemote(in); h != want[0] || p != want[1] {
			t.Errorf("parseRemote(%q) = %q, %q; want %q", in, h, p, want)
		}
	}
}

func TestGHReview(t *testing.T) {
	pr := func(fields, rollup string) string {
		return `{"data":{"repository":{"pullRequests":{"nodes":[{` + fields +
			`,"commits":{"nodes":[{"commit":{"statusCheckRollup":` + rollup + `}}]}}]}}}}`
	}
	for in, want := range map[string]*review{
		`{"data":{"repository":{"pullRequests":{"nodes":[]}}}}`:                                           nil,
		pr(`"number":43,"state":"OPEN","reviewDecision":null`, `null`):                                    {Ref: "#43", State: "open", Approval: "pending"},
		pr(`"number":1,"state":"OPEN","isDraft":true,"reviewDecision":"APPROVED"`, `{"state":"PENDING"}`): {Ref: "#1", State: "draft", Approval: "approved", CI: "running"},
		pr(`"number":1,"state":"OPEN","reviewDecision":"CHANGES_REQUESTED"`, `{"state":"FAILURE"}`):       {Ref: "#1", State: "open", Approval: "changes", CI: "failed"},
		pr(`"number":1,"state":"OPEN"`, `{"state":"SUCCESS"}`):                                            {Ref: "#1", State: "open", Approval: "pending", CI: "passed"},
		pr(`"number":1,"state":"OPEN","isInMergeQueue":true`, `{"state":"EXPECTED"}`):                     {Ref: "#1", State: "open", Approval: "pending", CI: "running", Queued: true},
		pr(`"number":45,"state":"MERGED"`, `{"state":"PENDING"}`):                                         {Ref: "#45", State: "merged"},
		pr(`"number":46,"state":"MERGED","latestOpinionatedReviews":{"nodes":[{"state":"APPROVED","author":{"__typename":"Bot","login":"copilot"}},{"state":"APPROVED","author":{"login":"ci-bot"}},{"state":"APPROVED","author":{"login":"a"}},{"state":"CHANGES_REQUESTED","author":{"login":"b"}},{"state":"APPROVED","author":{"login":"c"}}]}`, `null`): {Ref: "#46", State: "merged", Approvers: "a, c, copilot, ci-bot"},
	} {
		r, err := ghReview([]byte(in))
		if err != nil {
			t.Fatal(err)
		}
		if (r == nil) != (want == nil) || r != nil && *r != *want {
			t.Errorf("ghReview(%s) = %+v; want %+v", in, r, want)
		}
	}
	if _, err := ghReview([]byte(`{"errors":[{"message":"nope"}]}`)); err == nil {
		t.Error("graphql errors should be an error")
	}
}

// The badges are ccwt's, for the same states.
func TestGlyph(t *testing.T) {
	for _, c := range []struct {
		r     *review
		err   error
		dirty bool
		want  string
	}{
		{nil, nil, false, ""},
		{nil, errors.New("down"), false, "?"},
		{&review{State: "closed"}, nil, false, ""},
		{&review{State: "merged"}, nil, false, "✓"},
		{&review{State: "merged"}, nil, true, "±"},
		{&review{State: "open", CI: "passed"}, nil, false, "☐"},
		{&review{State: "draft"}, nil, false, "☐"},
		{&review{State: "open", CI: "running"}, nil, false, "▣"},
		{&review{State: "open", CI: "failed"}, nil, false, "☒"},
		{&review{State: "open", CI: "running", Queued: true}, nil, false, "■"},
	} {
		if got := glyph(c.r, c.err, c.dirty); got != c.want {
			t.Errorf("glyph(%+v, %v, %v) = %q; want %q", c.r, c.err, c.dirty, got, c.want)
		}
	}
}

func TestGLabReview(t *testing.T) {
	for in, want := range map[string]*review{
		`{"data":{"project":{"mergeRequests":{"nodes":[]}}}}`: nil,
		`{"data":{"project":null}}`:                           nil,
		`{"data":{"project":{"mergeRequests":{"nodes":[{"iid":"7","state":"opened","approved":true,"headPipeline":{"status":"RUNNING"}}]}}}}`:                                                                                                                        {Ref: "!7", State: "open", Approval: "approved", CI: "running"},
		`{"data":{"project":{"mergeRequests":{"nodes":[{"iid":"7","state":"opened","draft":true,"headPipeline":{"status":"FAILED"}}]}}}}`:                                                                                                                            {Ref: "!7", State: "draft", Approval: "pending", CI: "failed"},
		`{"data":{"project":{"mergeRequests":{"nodes":[{"iid":"7","state":"merged","headPipeline":{"status":"SUCCESS"}}]}}}}`:                                                                                                                                        {Ref: "!7", State: "merged"},
		`{"data":{"project":{"mergeRequests":{"nodes":[{"iid":"7","state":"opened","detailedMergeStatus":"CI_STILL_RUNNING","autoMergeStrategy":"merge_train","headPipeline":{"status":"RUNNING"}}]}}}}`:                                                             {Ref: "!7", State: "open", Approval: "pending", CI: "running", Queued: true},
		`{"data":{"project":{"mergeRequests":{"nodes":[{"iid":"7","state":"opened","approved":true,"detailedMergeStatus":"CI_STILL_RUNNING","autoMergeStrategy":"add_to_merge_train_when_checks_pass","headPipeline":{"status":"RUNNING"}}]}}}}`:                     {Ref: "!7", State: "open", Approval: "approved", CI: "running", AutoMerge: "merge train"},
		`{"data":{"project":{"mergeRequests":{"nodes":[{"iid":"7","state":"merged","approvedBy":{"nodes":[{"username":"project_123_bot_0123abcd","name":"ci[bot]"},{"username":"renovate","name":"Renovate","bot":true},{"username":"alice","name":"Alice"}]}}]}}}}`: {Ref: "!7", State: "merged", Approvers: "alice, ci[bot], renovate"},
		`{"data":{"project":{"mergeRequests":{"nodes":[{"iid":"7","state":"opened","headPipeline":{"status":"WAITING_FOR_CALLBACK"}}]}}}}`:                                                                                                                           {Ref: "!7", State: "open", Approval: "pending", CI: "waiting for callback"},
	} {
		r, err := glabReview([]byte(in))
		if err != nil {
			t.Fatal(err)
		}
		if (r == nil) != (want == nil) || r != nil && *r != *want {
			t.Errorf("glabReview(%s) = %+v; want %+v", in, r, want)
		}
	}
	if _, err := glabReview([]byte(`{"errors":[{"message":"nope"}]}`)); err == nil {
		t.Error("graphql errors should be an error")
	}
}

// A linked worktree is one wherever it is, from its top or below; the main
// checkout and what isn't git aren't.
func TestWorktreeOf(t *testing.T) {
	repo := initRepo(t)
	beside := repo + ".x"
	gitT(t, "worktree", "add", "-b", "x", beside)
	os.Mkdir(filepath.Join(beside, "sub"), 0o755)
	for in, want := range map[string][2]string{
		beside:                       {repo, beside},
		filepath.Join(beside, "sub"): {repo, beside},
		repo:                         {"", ""},
		filepath.Join(repo, "nope"):  {"", ""},
		"":                           {"", ""},
	} {
		if root, path := worktreeOf(in); root != want[0] || path != want[1] {
			t.Errorf("worktreeOf(%q) = %q, %q; want %q", in, root, path, want)
		}
	}
}

// The name the branch was pushed under, still there once origin deleted it
// and a fetch pruned its ref, as after a merge.
func TestPushedAs(t *testing.T) {
	repo := initRepo(t)
	gitT(t, "remote", "add", "origin", repo)
	gitT(t, "update-ref", "refs/remotes/origin/feature/x", "HEAD")
	gitT(t, "switch", "-c", "local")
	gitT(t, "branch", "--set-upstream-to=origin/feature/x")
	if got := pushedAs(repo, "local"); got != "feature/x" {
		t.Errorf("pushedAs = %q, want feature/x", got)
	}
	gitT(t, "update-ref", "-d", "refs/remotes/origin/feature/x")
	if got := pushedAs(repo, "local"); got != "feature/x" {
		t.Errorf("upstream gone: pushedAs = %q, want feature/x", got)
	}
	if got := pushedAs(repo, "main"); got != "" {
		t.Errorf("no upstream: pushedAs = %q, want empty", got)
	}
	gitT(t, "remote", "add", "upstream", repo)
	gitT(t, "update-ref", "refs/remotes/upstream/other", "HEAD")
	gitT(t, "branch", "--set-upstream-to=upstream/other")
	if got := pushedAs(repo, "local"); got != "" {
		t.Errorf("tracks another remote: pushedAs = %q, want empty", got)
	}
}

// The branch being rebased is still the branch while HEAD is detached.
func TestCheckedOutBranch(t *testing.T) {
	repo := initRepo(t)
	gitT(t, "switch", "-c", "feature")
	if got := checkedOutBranch(repo); got != "feature" {
		t.Errorf("checkedOutBranch = %q, want feature", got)
	}
	gitT(t, "switch", "--detach")
	os.MkdirAll(filepath.Join(repo, ".git", "rebase-merge"), 0o755)
	os.WriteFile(filepath.Join(repo, ".git", "rebase-merge", "head-name"), []byte("refs/heads/feature\n"), 0o644)
	if got := checkedOutBranch(repo); got != "feature" {
		t.Errorf("mid-rebase: checkedOutBranch = %q, want feature", got)
	}
}

// A second dowt is refused while the first holds the lock, and gets it once
// the first has let go.
func TestLockOnce(t *testing.T) {
	path := filepath.Join(t.TempDir(), "dowt.sock.lock")
	if err := lockOnce(path); err != nil {
		t.Fatal(err)
	}
	first := held
	if err := lockOnce(path); err == nil || !strings.Contains(err.Error(), "another dowt") {
		t.Errorf("second lock: %v, want refusal", err)
	}
	first.Close()
	if err := lockOnce(path); err != nil {
		t.Errorf("after the first let go: %v", err)
	}
	held.Close()
}

// What dowt shows of an MR as it goes through GitLab, asked as dowt asks
// (glabQuery) of a fake GitLab that does what GitLab does.
func TestGitLabStories(t *testing.T) {
	type step struct{ do, glyph, badges string }
	for name, steps := range map[string][]step{
		// Set to auto-merge while its pipeline runs: no train yet.
		"auto-merge, then the train": {
			{"approve", "▣", "open|approved by alice!|CI running"},
			{"autoMerge", "▣", "open|approved by alice|CI running, then merge train"},
			{"pass", "■", "open|approved by alice|merge train running"},
			{"trainPass", "✓", "merged|approved by alice"},
		},
		"auto-merge waits for approval": {
			{"autoMerge", "▣", "open|needs approval|CI running, then merge train"},
			{"pass", "☐", "open|needs approval|CI passed, then merge train"},
			{"approve", "■", "open|approved by alice|merge train running"},
		},
		"its own pipeline fails": {
			{"autoMerge", "▣", "open|needs approval|CI running, then merge train"},
			{"fail", "☒", "open|needs approval|CI failed"},
		},
		"off the train": {
			{"approve", "▣", "open|approved by alice!|CI running"},
			{"pass", "☐", "open|approved by alice!|CI passed"},
			{"autoMerge", "■", "open|approved by alice|merge train running"},
			{"trainFail", "☒", "open|approved by alice!|CI failed"},
			{"push", "▣", "open|approved by alice!|CI running"},
			{"pass", "☐", "open|approved by alice!|CI passed"},
			{"autoMerge", "■", "open|approved by alice|merge train running"},
			{"unapprove", "☐", "open|needs approval|CI canceled"},
		},
		"merged by hand": {
			{"approve", "▣", "open|approved by alice!|CI running"},
			{"pass", "☐", "open|approved by alice!|CI passed"},
			{"merge", "✓", "merged|approved by alice"},
		},
		"draft": {
			{"draft", "▣", "draft|needs approval|CI running"},
			{"autoMerge", "", ""}, // can't
		},
	} {
		g := &fakeGitLab{project: "g/p", branch: "b", mr: &fakeMR{state: "opened", pipeline: "RUNNING"}}
		for _, s := range steps {
			if !fakeActions[s.do](g.mr) {
				if s.glyph != "" || s.badges != "" {
					t.Fatalf("%s: %s can't happen", name, s.do)
				}
				continue
			}
			r, err := glabReview(g.graphql(glabQuery, map[string]string{"project": "g/p", "branch": "b"}))
			if err != nil {
				t.Fatalf("%s: %s: %v", name, s.do, err)
			}
			var badges []string
			for _, b := range reviewBadges(r) {
				badges = append(badges, b.text+map[string]string{"warn": "!", "error": "!!"}[b.kind])
			}
			// Colors are asked of approval only; CI failed is red, said by its glyph.
			got := strings.ReplaceAll(strings.Join(badges, "|"), "failed!!", "failed")
			if g := glyph(r, nil, false); g != s.glyph || got != s.badges {
				t.Errorf("%s: after %s: %s %s; want %s %s", name, s.do, g, got, s.glyph, s.badges)
			}
		}
	}
}

// The fake answers what GitLab answers, and only that.
func TestFakeGitLabGraphQL(t *testing.T) {
	g := &fakeGitLab{project: "g/p", branch: "b", mr: &fakeMR{state: "opened"}}
	for vars, want := range map[[2]string]string{
		{"g/p", "b"}:     `{"data":{"project":{"mergeRequests":{"nodes":[{"headPipeline":null,"iid":"7"}]}}}}`,
		{"g/p", "other"}: `{"data":{"project":{"mergeRequests":{"nodes":[]}}}}`,
		{"g/x", "b"}:     `{"data":{"project":null}}`,
	} {
		q := `query($project: ID!, $branch: String!) { project(fullPath: $project) { mergeRequests(sourceBranches: [$branch], first: 1) { nodes { iid headPipeline { status } } } } }`
		if got := string(g.graphql(q, map[string]string{"project": vars[0], "branch": vars[1]})); got != want {
			t.Errorf("%v: %s; want %s", vars, got, want)
		}
	}
	if _, err := glabReview(g.graphql(`{ project { mergeRequests { nodes { mergeTrain } } } }`, map[string]string{"project": "g/p", "branch": "b"})); err == nil {
		t.Error("a field GitLab doesn't have should be an error")
	}
}

// fakeSeen is what TestFakeGitLabIsGitLab compares of an MR: all of what
// GitLab says of where it stands, nothing of which one it is.
const fakeSeen = `{ state draft approved detailedMergeStatus autoMergeStrategy autoMergeEnabled headPipeline { status } mergeTrainCar { status pipeline { status } } }`

// TestFakeGitLabIsGitLab: every state real GitLab was seen to have an MR in
// (testdata/gitlab.jsonl) is one the fake gets to, by what can happen to an
// MR from its opening. With DOWT_GITLAB=host/group/project (glab logged in
// there), the MRs open in that project now, and the last merged, are seen
// too, and with -update kept in testdata/gitlab.jsonl.
func TestFakeGitLabIsGitLab(t *testing.T) {
	const file = "testdata/gitlab.jsonl"
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	seen := strings.Fields(string(b))
	if hp := os.Getenv("DOWT_GITLAB"); hp != "" {
		host, project, _ := strings.Cut(hp, "/")
		for _, state := range []string{"opened", "merged"} {
			out, err := run(".", "glab", "api", "graphql", "--hostname", host, "-f", "project="+project, "-f", "state="+state, "-f",
				`query=query($project: ID!, $state: MergeRequestState!) { project(fullPath: $project) { mergeRequests(state: $state, sort: UPDATED_DESC, first: 100) { nodes `+fakeSeen+` } } }`)
			if err != nil {
				t.Fatal(err)
			}
			var resp struct {
				Data struct {
					Project struct{ MergeRequests struct{ Nodes []any } }
				}
			}
			if err := json.Unmarshal(out, &resp); err != nil {
				t.Fatal(err)
			}
			for _, n := range resp.Data.Project.MergeRequests.Nodes {
				j, _ := json.Marshal(n)
				seen = append(seen, string(j))
			}
		}
		slices.Sort(seen)
		seen = slices.Compact(seen)
		if *update {
			if err := os.WriteFile(file, []byte(strings.Join(seen, "\n")+"\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}

	// Every state the fake gets to.
	reached := map[string]bool{}
	todo := []fakeMR{{state: "opened", pipeline: "RUNNING"}}
	for len(todo) > 0 {
		m := todo[0]
		todo = todo[1:]
		n, _ := pick(m.node(), selections(fakeSeen))
		j, _ := json.Marshal(n)
		if reached[string(j)] {
			continue
		}
		reached[string(j)] = true
		for _, do := range fakeActions {
			next := m
			if do(&next) {
				todo = append(todo, next)
			}
		}
	}
	for _, s := range seen {
		if !reached[s] {
			t.Errorf("GitLab has an MR so, the fake none: %s", s)
		}
	}
}
