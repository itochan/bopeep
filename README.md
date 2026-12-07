# bopeep

bopeep is a terminal board for Claude Code sessions running in
Herdr tabs. It sorts every session into five columns
(NEEDS YOU, WAITING ON OTHERS, WORKING, IDLE, CLEANUP), merges in your GitHub
review state, and closes finished tabs safely. The name comes from the nursery
rhyme "Little Bo-Peep has lost her sheep": it finds stray tabs and sessions and
brings them back.

## Install

```sh
go install github.com/itochan/bopeep/cmd/bopeep@latest
```

Requirements:

- Herdr (tested with 0.9.5) for the board's tab features.
  `bopeep tui` also finds the tabs from a terminal outside Herdr, as long as
  the default Herdr server is running; `Enter` then switches the tab in the
  terminal where Herdr is shown. Without a running server, it shows only
  GitHub rows and prints `herdr: not detected`.
- [`gh`](https://cli.github.com), authenticated, for GitHub review state.
- Claude Code with hooks.

## Setup

Print the settings snippet and merge it into `~/.claude/settings.json`:

```sh
bopeep hooks
```

The snippet registers `bopeep hook <Event>` for `SessionStart`,
`UserPromptSubmit`, `PostToolUse`, `Notification`, `Stop` and `SessionEnd`. It
also allows `bopeep title`, `ask`, `wait` and `link` without a permission
prompt, so sessions can report their own state.

The hook commands use the absolute path of the binary on purpose. A version
manager shim (mise, asdf and so on) adds a process start to every call, and the
hook runs on every tool use. `bopeep hooks` resolves the path for you, so run it
from the binary you want Claude Code to use.

The hook always exits 0, so it never blocks Claude Code.

`bopeep` must also be on your `PATH`: agents run `bopeep title ...` and the
other report commands by name, and the permissions in the snippet use the bare
name `bopeep`. The hook entries use the absolute path; the report commands use
the name.

To turn the hook off, set `BOPEEP_DISABLE=1`.

## Usage

Run `bopeep tui` in a Herdr tab, or in any terminal while Herdr runs. It
lists the sessions of every tab and the pull requests you were asked to
review or have already reviewed. Those pull requests are grouped by
repository within each column; `Enter` on a repository header folds or
unfolds it for as long as the board runs.

| Key     | Action                                                                                                            |
| ------- | ----------------------------------------------------------------------------------------------------------------- |
| `↑` `↓` | Select a row (`j` `k` work too)                                                                                   |
| `Enter` | Focus the row's tab; for a PR row without a tab, open a tab for it (see below); on a repository header, fold or unfold it |
| `x`     | Close the tab (see below)                                                                                         |
| `r`     | Refresh                                                                                                           |
| `q`     | Quit                                                                                                              |

A click selects a row or a repository header, and the mouse wheel moves the
selection like `↑` `↓`. Since the board takes the mouse, selecting text to
copy needs a modifier held while dragging (`Shift` in most terminals,
`Option` in macOS Terminal and iTerm2).

`Enter` on a PR row without a tab opens a Herdr tab in a local clone of the
repository and runs `claude -w '#N'` there, which checks the PR out in a new
worktree. The clone is the one a Herdr workspace already works in (the tab
opens in that workspace), else the one `ghq list -p -e` finds, when
[ghq](https://github.com/x-motemen/ghq) is installed (in a new workspace).
Without a clone, the PR opens in a browser. Pressing `Enter` again before
Claude starts focuses the tab opened for it. When Herdr is not detected,
`Enter` opens the PR in a browser.

A session working in a `claude -w '#N'` worktree is linked to PR #N of its
clone's `origin` without `bopeep link`.

`x` closes the tab after checking that nothing is lost. It asks for
confirmation if there is unsent input, the agent is blocked, a question is
unanswered, or another pane in the tab is working. The closed session is
recorded in `closed.jsonl`, so it comes back if its PR gets new commits or a
re-request. If the
tab was in a linked git worktree whose PR is merged, which has no uncommitted
changes and which no other open pane works in, bopeep offers to remove the
worktree and warns if ignored entries (for example `.env`) would be deleted.
It never uses `--force`.

Sessions can report their own state with these commands, which the SessionStart
hook explains to Claude:

```sh
bopeep title "fix flaky login test"
bopeep ask "Should the retry be per request or global?"
bopeep wait --on alice "fix review comments"
bopeep link example/app#123
```

`link` takes a pull request or issue URL, or `owner/repo#N` for a pull
request. To link an issue, pass its full URL.

`ask` and `wait` clear themselves when you send the next prompt.

## Columns

| Column            | A row is here when                                         | Detail shown                                            |
| ----------------- | ---------------------------------------------------------- | ------------------------------------------------------- |
| NEEDS YOU         | the session asked a question                               | `ask: <question>`                                       |
|                   | the agent is blocked on a permission prompt                | `blocked`                                               |
|                   | a PR you reviewed has new commits                          | `#N new commits`                                        |
|                   | your review was re-requested                               | `#N re-requested`                                       |
|                   | a PR is in your review queue and has no tab                | `review #N (not started)`                               |
|                   | Herdr reports a result you have not seen                   | `done`                                                  |
| WAITING ON OTHERS | the session said the next move is someone else's           | `<who>: <what>`                                         |
|                   | you reviewed a PR and the author must fix it               | `<author>: fix`                                         |
| WORKING           | the agent is working                                       | `working`                                               |
| IDLE              | none of the above                                          |                                                         |
| CLEANUP           | the session's PR is merged or closed                       | `#N merged` / `#N closed`                               |

The first matching rule wins, top to bottom in this order: ask, blocked,
working, merged or closed, new commits, re-requested, review queue, done,
wait, waiting on the author.

## What it stores

Data lives in `$XDG_STATE_HOME/bopeep` (`~/.local/state/bopeep` by default):

- `events/<session_id>.jsonl`: one line per hook event, with the event name,
  time, session id, working directory, transcript path, Herdr or tmux pane ids,
  notification type, session start source, and the text of `title`, `ask`,
  `wait` and `link` reports.
- `cache/github.json`: the last GitHub snapshot.
- `closed.jsonl`: sessions closed from the board.

The hook does not store prompt text or tool input and output. It never reads
the transcript, and it makes no network calls. The board reads the transcript
file in place, read-only, to find a title and PR links.

## Hook latency

`scripts/bench-hook.sh` builds the binary into a temporary directory and times
`bopeep hook Stop` with [hyperfine](https://github.com/sharkdp/hyperfine),
using `internal/hook/testdata/stop.json` as stdin and a temporary state
directory (`hyperfine -N --warmup 20 --runs 200`).

Measured on an Apple M4 Pro, macOS 27.2.1, Go 1.27.4, hyperfine 2.0.0:
about 6 ms per call (mean 5.7 to 6.3 ms, standard deviation 1.5 to 1.9 ms over
three runs of 200). Results vary with machine load.

## Development

```sh
mise install
hk install --mise
mise run check
```

`mise run check` runs the linters (through `hk`) and `go test -race ./...`.

## Roadmap

- tmux support
- `bopeep poll` and notifications

## Acknowledgements

The board design was inspired by agent-board in sorah/config.

## License

MIT
