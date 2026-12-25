# dowt

A [dense](https://github.com/mkmik/dense) Extension that shows, next to each
Space, where its worktree's review stands, and makes new worktrees.

Every Space gets a small panel in the sidebar box named `details`:

- the branch checked out in the Space's working directory;
- in the bottom right, in grey, what the branch changes since it left main
  (origin's, when there is one), commits and uncommitted work together: lines
  added and deleted (`+12 −3`), files git doesn't track yet (`?2`), and `*`
  when anything isn't committed; nothing when there's none. Asked again
  every 30 seconds, as the ✓'s safety is;
- its PR (GitHub) or MR (GitLab), if there is one: open, draft, merged or
  closed; approved or not; CI running, failed or passed; and its title,
  which opens it in the browser;
- a toolbar of buttons, drawn like dense's own (grey symbols):
  - **↻** asks again, now, about this Space's directory only: it fetches
    origin's main (for a worktree), then looks up the branch, the PR/MR, the
    badge, uncommitted changes and whether **✓** is safe, without waiting
    for the next round.
  - **+** opens a sheet that asks for a title for the new Space (left
    empty, the worktree's name). **Create** makes a new worktree of the
    Space's repo, with a random name like `dreamy-foraging-hickey`, at
    `<repo>/.claude/worktrees/<name>` on a new branch `worktree-<name>`
    started from the upstream of the main checkout's branch (usually
    `origin/main`), with copies of the ignored files `.worktreeinclude`
    names. Then it adds a Space for it, under the Space of the repo's main
    checkout, with a terminal tab open in it, and switches the window you
    clicked in to it. Under the title, a **Command** (`claude`, `codex`, …)
    and a checkbox, **Run in its terminal**: when it is on, the new terminal
    runs that command in your shell, as if you had typed it, and leaves you
    in the shell when it exits. dowt remembers both, for the next **+**, in
    `~/.local/state/dowt/start.json`.
  - **✓** ("done, clean it up") is on Spaces whose directory is in a
    linked git worktree: one the **+** made, or any other, wherever it is
    and whatever its branch is called. It is green when removing it is safe: the branch is merged into
    `main` or `origin/main` (also squash-merged), nothing is uncommitted, and
    no Claude Code is working there. A click then removes the worktree, its
    branch and the Spaces on it, with their tabs and terminals, without
    asking. It stays grey when it isn't safe; a click then opens a sheet
    saying why, with **Remove anyway**. Safety is checked again every 30
    seconds, and once more by the removal itself.

  - **flame** opens a sheet of the tabs using the most CPU, top first, in %
    of all the machine's cores. A click on one shows that tab and closes the
    sheet.

**Done** (✓), **New worktree** (+), **Refresh** and **CPU by tab** (the flame) are also in dense's command palette (⌘⇧P), under
dowt, for the Space shown. A key can be bound to them in dense's config:

```ini
keybind = cmd+shift+d=extension:dowt:removeWorktree
keybind = cmd+shift+r=extension:dowt:refresh
keybind = cmd+shift+n=extension:dowt:newWorktreeNow
keybind = cmd+shift+u=extension:dowt:showLoad
```

From a key or the palette, + opens its sheet, as a click on it does. (A dense
too old for that makes the worktree at once instead, its Space titled with the
worktree's name, and runs what the sheet last ran.)

From a key or the palette, an unsafe ✓ refuses, and turns grey, rather than
opening the sheet.

dowt keeps every live Space's review and safety fresh, not only the ones on
screen: a review is asked for again every 2 minutes while its panel is shown
and every 5 minutes otherwise (safety: 30 seconds and 2 minutes). So the
badges stay true in the background, and a panel shows what's known at once
when you switch to it, without waiting on the forge.

Each Space also gets a badge in dense's sidebar, the same ones ccwt puts
there: `✓` merged (`±` if the worktree has uncommitted changes); while it is
open, `☐` waiting on review, `■` on a merge train or in the merge queue, `▣`
CI running, `☒` CI failed; `?` once the forge has failed to answer for 10
minutes. A Space with no review, or a closed one, has no badge. dowt
replaces only these glyphs, and leaves other badges on the Space alone.

While the machine is busy, the Spaces to blame also get a `🔥`. Every 10
seconds dowt measures how much CPU everything under each terminal uses,
including programs that have already ended, such as a build's compilers, and
averages that with the measures before it.

- Busy is 50% of all the cores in use (`busy_percent` in the config). The 🔥
  goes away once that falls under 35% (0.7 of the setting).
- A Space gets it when its tabs together use at least half of what the top
  Space's do, and at least 15% of the CPU in use. So 45 and 42 both get it; of
  90 and 10, only the first; and nobody does when it's all a browser or a VM.
- A program that detached itself from its terminal (a daemon, a container's
  VM) isn't counted for any tab: it is in the sheet's "everything else".

macOS only.

dowt also puts the review's link on the Space, in the annotation
`link.den.mkm.pub/review`. Paste a PR or MR link (or a page of it, such as
its diff) into dense's Open Space (⌘K) or sidebar filter, and it finds the
Space. The link isn't shown, and isn't a tag, so it doesn't crowd `#`. Any
other `link.den.mkm.pub/<kind>` annotation works the same way, such as an
`issue` link to a Jira ticket put there by hand:

    dennet annotate space <space> link.den.mkm.pub/issue=https://…/browse/KEY-1

dowt also puts the worktree's branch on the Space, in the annotation
`git.den.mkm.pub/branch`. The worktree's path is already there, as the
Space's `spec.workingDir`.

To keep "merged" true to the forge, dowt fetches `main` (`master` where there
is no `main`) from `origin` every minute, in the repo of each worktree a Space
is on, and at once when a review comes back merged while its ✓ is still grey.

Worktrees, branches and locks are laid out as ccwt lays them out, so the two
work on each other's worktrees.

## Config

dowt reads `~/.config/dowt/config.toml` (`$XDG_CONFIG_HOME/dowt`, or
`-config`), if there is one. Settings, other than `busy_percent`, are per forge, under the forge's host,
as `origin` points at it. dowt reads it again every 10 seconds, so an edit
takes without a restart; one that doesn't parse is logged and ignored.

**`busy_percent`**, at the top of the file, is how much of all the cores has to
be in use before a Space gets a 🔥 (50 if not set):

    busy_percent = 60

**`web_url`** is where the panel opens that forge's reviews, instead of on
the forge, such as a local code review tool. The review's link keeps its
path; only its scheme and host change:

    [forge."gitlab-master.nvidia.com"]
    web_url = "http://127.0.0.1:7777"

opens `https://gitlab-master.nvidia.com/g/p/-/merge_requests/1` as
`http://127.0.0.1:7777/g/p/-/merge_requests/1`.

It changes only the link the panel's button opens. dowt still talks to the
forge itself, and the `link.den.mkm.pub/review` annotation keeps the
forge's link, so pasting one into dense still finds the Space.

## How it works

dowt is a controller. It watches dennet's Spaces and Surfaces. For each
Space it keeps one Surface named `dowt-<space>`, of kind `ui`, in the
`details` box. It creates the missing ones (also one you closed) and deletes
the ones whose Space is gone or archived.

dense draws those Surfaces by connecting to dowt's Unix socket and speaking
A2UI 1.0. dowt asks `gh` or `glab` (picked from where `origin` points) about
each panel's branch at most every 2 minutes, 4 at a time.

## Run

    go install github.com/mkmik/dowt@latest
    dowt

It needs a dense whose catalog has `ToolbarButton`, dennet running, and `git`
and `gh`/`glab` on `PATH`; with `git-tree-merged` there too, it recognizes
more squash and rebase merges as merged. To
remove its panels, stop it and `dennet delete extension dowt`; otherwise
dennet removes them 10 minutes after dowt stops.

## Test

`go test ./...` also writes every kind of panel to `testdata/panels.jsonl`
(`go test -update` once a change to them is meant). dense's
`macos/A2UICheck/check.sh testdata/panels.jsonl` checks them against dense's
catalog in a minute or two, without building dense; CI checks them against
dense's main, and dense's CI checks dowt's main against each dense change.

To change what the panel shows, edit `view` in `ui.go`; for another forge,
`lookup` in `forge.go`; for worktrees, `worktree.go`.
