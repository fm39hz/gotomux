# AGENTS.md

This file provides guidance to AI coding agents when working with code in this repository.

## What this is

Go CLI (`gotomux`, module `github.com/fm39hz/gotomux`) for picking/creating tmux sessions from live sessions, saved presets, and zoxide paths. Interactive fzf-style combobox via Bubble Tea; state in SQLite. Ships a second binary, `gotomuxd`, an optional user daemon that pre-warms the picker's data.

## Commands

```bash
make build          # ./gotomux
make build-all      # + ./gotomuxd
make run            # picker; ARGS='-f' / '-e name' / '-p'
make test           # go test ./...
make bench          # go test ./internal/picker/ -bench=. -benchmem
make fmt vet        # gofmt -w . ; go vet ./...
make install-all    # CLI + daemon + systemd user unit (enables gotomuxd)
make pkg            # Arch package -> dist/*.pkg.tar.zst
# releases are fully automatic (semantic-release in CI); no manual tag step
make help           # all targets
```

Single test / package:

```bash
go test ./internal/template/ -run TestShapeKey -v
go test ./... -count=1 -short      # what CI runs
```

Test gating (matters when a test "doesn't run"):

- `-short` skips live-tmux tests in `internal/tmux/load_test.go`, `internal/tmux/control_test.go` and `internal/daemon/daemon_test.go`. The `unit` CI job runs `gofmt`, `make vet`, `make sqlc-check`, `make migrations-check`, `make build-all`, `govulncheck`, and `go test ./... -count=1 -short -race`; the `integration` job installs `tmux 3.8a` (via `.github/actions/install-tmux`) and runs `go test ./... -count=1 -race`. Locally, run without `-short` to exercise real `new-session`/`split-window` and the control-mode transport.
- Env-gated, off by default: `MIGRATE_USER=1` (`template/migrate_user_test.go`), `RECONCILE_USER=1` (`template/reconcile_test.go`) — these touch the *real* `~/.config/gotomux/shapes`. `STARTUP_BENCH=1` (`picker/startup_bench_test.go`).

**Any test that touches tmux must go through `tmuxtest.Isolate` (`internal/tmuxtest`). Never set `TMUX_TMPDIR` by hand and never call `kill-server` in a test.** Setting `TMUX_TMPDIR` is not sufficient isolation: if the directory does not exist, tmux **silently ignores it**, `start-server` still returns 0, and the test operates on the developer's default socket — so the cleanup `kill-server` destroys their live sessions with no error anywhere. This is not hypothetical; it happened while building the control-mode transport. `Isolate` creates the directory, then *proves* isolation by checking `#{socket_path}` is inside it, and registers teardown only after that check passes. Verified discriminator: with the dir present the socket is `$TMUX_TMPDIR/tmux-<uid>/default`; with it absent the socket is `/tmp/tmux-<uid>/default`.

**Store tests must use `isolatedStore` (`internal/store/learn_test.go`), never `store.Open()` without redirecting the data dir.** Three tests used to run against the developer's real `state.db` — one with a comment admitting it — so `go test ./...` mutated live presets.

**The store never reads outside its own data dir.** `store.migrateLegacyDB` used to copy `state.db` from the pre-Goose `tmux_project`/`go-tomux` dirs (found through `HOME`/`XDG_DATA_HOME`, ignoring `cfg.DataDir`) into any data dir whose `session` table was empty. Those databases have 5 of the 11 tables Goose adoption requires, so the copy always ended in "no reliable schema version": every `isolatedStore` test failed on a machine holding one, and deleting the last preset made the next open overwrite the live `state.db` and refuse to start. It was removed; do not reintroduce a file-copy import keyed on "no presets".

No linter beyond vet. Releases are fully automatic: `release.yml` runs semantic-release on every push to master. While the latest tag is 0.x, every ordinary commit (`feat`/`fix`/`perf`/`revert`) bumps **patch** and only `BREAKING CHANGE`/`!` bumps minor — semantic-release has no built-in 0.x handling (its defaults would turn a breaking change into v1.0.0), so the band-specific rules live explicitly in `.releaserc.cjs`, and crossing into standard semver (`feat`→minor, breaking→major) is a deliberate flip of `preOne` there. Each release creates the `v*` tag, rebuilds both binaries inside the prepare hook with the version injected into `main.version`, attaches them to the GitHub Release, then pushes the Arch package to AUR. Never tag by hand.

**Version identity has two orthogonal axes; never merge them.** `pkgver` is *which code* (a `v*` tag, owned by semantic-release); `pkgrel` is *which recipe*. Measured: `vercmp 0.4.5 0.4.5-1` is **0**, so a fix confined to the packaging layer is invisible to pacman unless `pkgrel` moves. `release.yml` therefore bumps it from the version AUR is currently serving — read back over the public RPC (`v=5`, not `v=1`; the repo's `PKGBUILD.aur` is a template CI rewrites and never commits back, so it cannot be the source of truth for `pkgrel`) — and pushes without a new tag. Only files that live *in the AUR repository* can ride that bump: `PKGBUILD.aur` and the `dist/gotomux.install` asset. `dist/gotomuxd.service` and `man/gotomux.1` come from the immutable `v$pkgver` source tarball, so they need a tag; bumping `pkgrel` for them would announce a fix the rebuilt package does not contain. Do **not** copy the Arch schema upstream: `semver.Compare("v0.4.5-1", "v0.4.5")` is **-1** — Go reads `-1` as a pre-release, i.e. *older* than the release it is the first packaging of — and `+` disagrees outright, semver ignoring build metadata while `vercmp` counts it.

`main.version` must never be ambiguous about which commit produced a binary. Release and AUR builds carry the bare tag; every local path (`make build`, `make run`, `make install`, `make pkg`) injects `0.4.5.r<N>.g<sha>[.dirty]` from one shared `git describe --tags --long --dirty --match 'v*'` + sed, defined in the Makefile and mirrored in `pkgver()`. Keep the two derivations identical, and keep `--dirty`: an uncommitted tree printing exactly its tag commit is worse than printing `dev`.

**makepkg runs `prepare()`/`build()` from `$srcdir`, not `$startdir`, and `git archive`/`git diff` take the current directory as an implicit pathspec.** From `$srcdir` — itself git-ignored — `git archive HEAD` emits a 10 KB empty archive and `git diff HEAD -- .` an empty patch, so `prepare()` exits 0 having extracted nothing and `build()` dies on "no Go files"; even where it does build, uncommitted work is silently dropped from the package. Always `git -C "$startdir" …`.

## Architecture

```
main.go               CLI entry: flags, daemon probe, freeze/edit/profile paths
cmd/gotomuxd/         daemon entry (thin; all logic in internal/daemon)
internal/
  config/    config.toml + env-driven Config, XDG dir resolution (every path goes through this)
  model/     Recipe/Baseline/ObservedSession domain contracts; Session is a compatibility DTO
  daemon/    poll loop, tmux control-socket cache, Unix-socket IPC
  event/     tiny in-process pub/sub (freeze.done, shape.saved)
  picker/    Bubble Tea UI, Source registry, ranking, zoxide, git enrich
  project/   project root walk, session-name sanitize, children, git
  store/     SQLite: presets, usage, pairs, transitions, shapes, placement, forks, zox cache
  template/  shape derive/bake/label, JSON format, config-dir mirror, freeze glue
  tmux/      Ctl adapter over pinned gotmux executor/control transport, freeze, load, pane detect
  toolclass/ tool vocabulary (built-in + config [tools] + agent heuristic), script unwrapping, chrome roles, icons
```

### Two run modes — this is the main branch point

`runPicker` dials `$XDG_DATA_HOME/gotomux/gotomux.sock` with a 50ms timeout.

- **Daemon present** → `runPickerIPC`: one `list` request returns sessions, presets, zoxide rows, pair scores, transition scores, usage, and git branches already computed. The picker paints from that payload (`picker.NewModelFromDaemon`, `picker.PreloadCache`) with no filesystem or tmux I/O on the hot path. Connecting also sends a `connect` request so the daemon records telemetry.
- **No daemon** → `runPickerStandalone`: three goroutines in parallel (tmux ctl, store open, project root walk), then `picker.RunPicker`.

**Both paths must stay behaviorally identical.** Any new picker input needs a standalone source *and* a daemon cache field + `daemon.Response` field. IPC failures (bad response, 2s decode timeout) silently fall back to standalone — never make IPC a hard dependency.

### Daemon

`daemon.New` starts the tmux server (`start-server`, `exit-empty off`), dials tmux's own control socket directly via `tmux.StartControl` (no `tmux -C` subprocess), opens the store, then polls every `PollInterval` (10s). Each poll re-runs `ensureServer` / `ensureDB` (store `Ping` + reopen on failure) / `syncNow`.

- `syncNow` lists sessions in **one** control-socket round trip (`list-sessions` + `list-panes -a` combined — `-s` without a target covers only one session, parsed by `tmux.ParseLiveOutput`), diffs against `lastSeen` to record open/pair telemetry, and refreshes the caches. Directed transitions (`transition` table) are learned the same way: when the attached-set diff shows exactly one session lost a client and exactly one gained one (past the hidden control session), that prev→next switch is recorded. Ambiguous multi-client churn is dropped.
- `stateVersion` is an atomic counter; `list` requests carrying a matching `Version` get an empty 304-style response.
- Git branches are computed lazily on the first `list` (`ensureGitBranches`), not in `New` — cold disk I/O must not block startup.
- Single-instance is enforced twice: `flock` on `$XDG_RUNTIME_DIR/gotomux-<hash>.lock` plus stale-socket detection in `listenWithGuard`.

Perf is the point of this package. Recent commits are all deferral work (defer zoxide query, move git enrich into the daemon). When touching it, keep expensive work off `New()` and off the IPC response path.

#### tmux control mode — measured constraints

Full list (tmux 3.7b, each constraint killed a plausible design): **`docs/specs/control-mode.md`** — read it before touching the control transport or `ParseLiveOutput`. The load-bearing invariants:

- **Never start the tmux server** from the daemon (systemd makes every pane a transient scope under the starting unit; stopping gotomuxd then destroyed real sessions). Attach only when `tmux.ServerRunning()` is already true, else stay `Ready=false`.
- The only non-perturbing client is a **dedicated hidden session** (`tmux -C new-session -A -s __gotomuxd -- cat`); it is visible to listings, so every consumer must filter `__gotomuxd`.
- gotmux owns control framing, command quoting and event decoding. Keep its connection bound only to the hidden session; the command adapter uses ExistingOnly except for explicit session/server creation.
- **Events cover membership only** (`%sessions-changed`); timestamps need the periodic poll — keep both.

### Shapes — the non-obvious core

A **preset** is a full session instance (paths, commands). A **shape** is its *essence*: window topology + pane count + split class + tool intent, with all paths and session-specific names stripped.

- `template.ToShape` derives a shape; `template.ShapeKey` hashes it (sha256, first 8 bytes hex) → id `shape-<key>`. Same essence ⇒ same id, so shapes dedupe naturally.
- `tmux.ToolIntent` reduces a pane command to a tool name; `toolclass` decides what counts as a shell (dropped, including `gotomux` itself) vs a real tool. Window names are re-derived into neutral chrome roles (`editor`/`shell`/`files`/`git`/`agent`) — a window named after the project gets renamed to its role.
- One shape is **sticky** (`sticky` table, single row). Creating a session from Create/Zoxide bakes the sticky shape into the project root (`template.ConnectProject` → `bakeShape`).
- **Placement** (`template/placement.go`) learns per-pane cwd slots as a pattern string — `R` = project root, `C0`/`C1` = `project.Children(root)[k]`, panes joined by `,`, windows by `|`. Learned only from freeze; all-root patterns are not worth recording. Bake uses `BestPlacement` when confident, else all-root.
- **Forks** (`template/fork.go`) learn window-level units keyed `paneCount|split|tools` (e.g. `2|even-vertical|nvim,`) with hit counters, so common window shapes can be recomposed.
- **Tool binding** (`template/toolbind.go`, table `tool_binding`). The shape key hashes tool *classes*, so claude, codex and omp panes give one shape; its `agent` slot means "this project's agent". `bakeShape` resolves each bindable class (`editor`/`files`/`git`/`agent`) once per bake: the project's tool (most recent day, then most used, then name), else that class's tool used most recently anywhere, else the shape's own. A template that mixes two tools of one class keeps them; a learned name that is not on `PATH` is skipped. Learned on freeze (`ObserveTools`) and by the daemon from live panes (`learnTools`: one hit per pane process per foreground command, never per poll). **The choice is made only at bake**: the baked recipe carries the concrete command, so load, reload and reconcile of that session never consult bindings — learning only affects sessions baked later.
- **Identifying a tool.** tmux and `/proc/<pid>/comm` report `node` for the pi agent (measured, both as the pane's start command and typed in a shell). Interpreter panes resolve to their script (`toolclass.ScriptTool`: `node …/bin/pi` → `pi`, `…/pi-coding-agent/dist/cli.js` → `pi-coding-agent`, `python -m aider` → `aider`), from the start command first, then the interpreter's argv. A cached process snapshot can predate a tool started moments ago, so `tmux.PaneTool` rereads it when the cache cannot name the script, and freeze always reads it fresh.
- **Classifying a tool**: `[tools]` in config.toml first (a binary listed under two classes takes the first in editor, files, git, agent order — never map order), then the built-in vocabulary, then an agent name heuristic (`coding-agent`, `claude`, `codex`, …). Shells cannot be reclassified. `classify.WindowRole` uses the same vocabulary for window names.

Placement and fork learning are silent and never user-facing. They fire from `observeAfterShape`, which runs via the event bus on `freeze.done` (or inline if no bus is set — `cmd/gotomuxd` sets none, `main.go` does via `initEventBus`).

### Config-dir mirror

Every shape is mirrored to `$XDG_CONFIG_HOME/gotomux/shapes/<label>--<id8>.json` (`template/config.go`). `ensureShapesReady` syncs config→DB on read; `mirrorAfter` reconciles DB→config after writes. Legacy `layouts/` is auto-renamed to `shapes/`.

**Authorship is decided by content, never by timestamps.** `shape.mirror_sig` stores the signature of the body last written to `shape.mirror_path`; on import, a file whose signature still matches is ours and the DB stays authoritative, while any difference means a human edited it and the file wins. The rule used to be `mtime > dbUpd`, and since both sides are unix *seconds* while a freeze writes the row and the file inside the same second, ties were routine — and a tie meant "DB wins", silently destroying the edit. There is also no `sync.Once` around the import any more: with one, a daemon alive for hours imported the directory exactly once at startup and could never see an edit again.

**The sweep only removes what it can prove is disposable** (`sweepStaleMirrors`): a file that does not parse, or one that resolves to a shape the DB already wrote under its canonical name. A file that parses but names a shape the DB does not know is **kept** — the next import adopts it. The old sweep deleted everything it had not written in that pass, which took hand-authored shapes.

### Edit / shape file format is JSON

Documented in the header comment of `internal/template/edit.go` (`Format`/`Parse`). Product vocabulary only — never tmux dump strings, absolute paths, or percentage ratios in a pure shape:

```json
{
  "id": "shape-2942bbbd21e65a14",
  "label": "nvim+v2+yazi",
  "windows": [
    { "fork": "1||nvim", "name": "editor", "panes": [{ "cmd": "nvim" }] },
    { "name": "shell", "split": "even-vertical", "panes": [{}, {}] }
  ]
}
```

`split` ∈ `even-horizontal | even-vertical | main-* | tiled`; omitted means bake infers. Empty `cmd` means default shell. Legacy key `layout` is still accepted on parse. Instance presets may additionally carry `cwd`.

### Picker sources & ranking

`Source` = `Snapshot()` (paint) + `Refresh()` (background `tea.Cmd`) + `FlattenFilter(query)` (per-source cap / hide-when-typing). Order is create → tmux → preset → zoxide. Dedup uses normalized path, falling back to name only when path is absent; Active → Preset → Create → Zoxide priority selects one row for the same project, while same-name projects at different paths remain separately selectable (zoxide rows too: `zoxide.RowsChecked` is unique per root, never per name). Item IDs include name and normalized path. Create hides itself once a query is typed; zoxide caps at `ZoxideCap` (40) only when the query is empty.
#### Cold start — where the time actually goes (measured, do not re-derive)

Measured with `hyperfine` on ~300 zoxide entries. `gotomux -p` profiles the **standalone** path only; it never consults the daemon.

- **The zoxide cache is keyed by content, not by age.** Deriving rows from raw paths costs ~0.9ms *per path* — `project.Session` → `FindProjectRoot` walks up stat-ing for project markers, ~10k `stat()` calls for a 300-entry list, ~270ms cold — plus ~50ms for the `zoxide query -l` fork itself. A 30s time-based expiry used to discard the already-derived rows in `zox_item`, so **almost every invocation paid ~340ms** (30s is shorter than the gap between two picker opens). Now: `zox_meta.sig` stores `zoxide.Signature(paths)`; the paint serves persisted rows regardless of age, and the background `Refresh` re-derives only when the path list actually changed. The one remaining synchronous rebuild is an empty `zox_item`, i.e. genuinely the first run ever. Do not reintroduce an age-based expiry.
- **Deriving the ranking context must not fork.** `newContext` used to call `CurrentSession` + `CurrentSessionPath` — two tmux forks, ~5.5ms, roughly half the standalone construction — for data already available: `$TMUX`'s third field is the session index and `LiveSession.ID` carries `#{session_id}`. It now resolves from the live list already fetched, with `CurrentContext` (one fork) only as a fallback. The session id enters through `Deps.SessionID` so nothing deep in the package reads the environment.
- **Binary size is not a lever.** `modernc.org/sqlite` is +4.3 MB of the 9.7 MB CLI, but demand paging never reads unused pages: cold `gotomux -v` is 5ms against 3ms for a 1.6 MB binary. Removing sqlite from the CLI would buy ~2ms and cost a large refactor.
- **`IsNoServerError` must read `ExitError.Stderr`, not just the message.** tmux writes "no server running on …" to stderr, and `exec.Cmd.Output()` puts it in `ExitError.Stderr` while `err.Error()` is only "exit status 1". Matching the message alone made the function always false on the `ListLive` path, so its `return nil, nil` branch was dead and `gotomux -f` with no server reported a raw exit status.
- **`prewarm` is gated on rotational storage** (`/sys/block/<dev>/queue/rotational`). It reads ~12 MB into the page cache at daemon start, which took the cold picker from ~285ms to ~13ms on this project's HDD dev machine and is pure waste on an SSD. `[daemon] prewarm = "on"` overrides, `"off"` disables.
- **The daemon must checkpoint the WAL.** It holds the connection open for its whole life, so SQLite never gets the last-connection-close that normally checkpoints; the WAL was observed at 1.3 MB against a 124 KB database, and every client read walks the WAL index. `store.Checkpoint()` (PASSIVE) runs on the 60s zoxide cadence — often, so it stays cheap.

Current numbers: standalone ~13ms warm, ~16ms after an idle gap; startup alone (`-v`) ~5ms; IPC round trip ~1.2ms for a 45 KB payload; building the model from a payload ~150µs.

Ranking (`internal/picker/score.go`) is a **tiered tuple sort**, not a score sum: `tier > recency > cooccur > trans > kind > detail > pathQ > idx`. Frecency comes from the `usage` table (day-decayed opens minus kill penalty, pure integer math). Multi-token queries AND together: tier = worst token's tier, detail = sum. Matching folds diacritics (Vietnamese `đ`→`d`) and splits labels on delimiters plus CamelCase/acronym boundaries.

Inside tmux (`Context.Session` set), items matching the current session name or path are dropped and co-occurrence scores from the `pair` table plus directed switch scores from the `transition` table apply. Outside tmux, everything is visible and cooccur/trans are 0. Same algorithm either way — only the inputs change.

To add a source: implement `Source`, register in `defaultSources`, and give it a `Kind` in `kindRank`. Remote-tmux is the deferred plan (`docs/todo.md`); it would connect by `Item.Src`/`Host`.

### Store

`$XDG_DATA_HOME/gotomux/state.db`, pure-Go `modernc.org/sqlite`, WAL + `synchronous=NORMAL` + 1s busy timeout. Goose owns all schema changes; sqlc owns generated query plumbing. Migrations are additive, versioned, and immutable once released. Tables: `session`/`window`/`pane` (recipes, cascade delete), `baseline` (desired recipe plus last incarnation snapshot), `reconcile_journal`, `usage`, `pair`, `transition`, `zox_meta`/`zox_item`, `shape`, `sticky`, `placement`, `fork`, `tool_binding`.

The baseline envelope `logical_id` must agree with the `LogicalID` inside its JSON body; a mismatch is corruption and must be reported. Do not infer identity from names or rewrite unidentified legacy baselines during adoption. Explicit freeze may replace the desired baseline and atomically abort stale reconcile journals.

`store.Storer` is the compatibility interface for picker/shape paths. `store.RecipeRepository` and `store.BaselineRepository` are the typed identity/reconcile boundaries; production `*store.Store` implements both. Keep raw SQL in sqlc query files and update generated code with `sqlc`.

### Connect behavior

Inside tmux (`$TMUX` set): switch to the observed session ID. Outside: attach to the observed session ID. `Load` returns an error if its name already exists; callers must resolve/attach explicitly. Enter on Create/Zoxide: attach a same-name live session only when its observed project root matches; an identified name collision stops before creation. With no live or identified-name conflict, bake the sticky shape as a new instance.

**A baseline is a reconcile contract, never a name reservation.** On Create/Zoxide, an identified baseline with no preset blocks the name only while its logical session is live: live under another name (renamed in tmux) and same project root → attach that owner; different root → refuse; not live anywhere → it is orphaned and `SaveReplacementBaseline` takes the name over in one transaction (re-checks no preset and the same old logical ID, aborts its journals). The old rule refused every identified baseline, so any session created from Zoxide/Create and later killed locked its own name forever. `Store.Delete` (`^d`) removes the preset's baseline (by name and by logical ID) and aborts its journals in the same transaction. A save that displaces another preset (same project root, or a legacy alias of the name) does the same for that victim (`dropDisplacedPreset`), sparing the contract of the logical session being saved. Preset rows instantiate their saved recipe by logical identity.

`project.FindProjectRoot` walks up for `project.godot`, `.git`, `package.json`, `Cargo.toml`, `go.mod`. `project.SessionName` sanitizes the basename to `[a-z0-9-]`.

## Config

Settings resolve in two layers: **defaults < `$XDG_CONFIG_HOME/gotomux/config.toml`** (`internal/config/config.go`). There is deliberately no environment layer: the file is the single inspectable source, so a stray exported variable can never half-override an edit. The XDG_* base-dir variables locate the installation but are not gotomux configuration. Add new tunables to `Config`, never as scattered `os.Getenv` calls, and thread `*config.Config` through rather than reading the environment deep in a package.

File keys (TOML, mirror the struct; unknown keys are reported and ignored, malformed entries degrade to defaults):

| Key | Default | Effect |
| --- | --- | --- |
| `data_dir` / `config_dir` | XDG | override base dirs (the file cannot relocate its own directory — that comes from `XDG_CONFIG_HOME` only) |
| `poll_interval` | `"10s"` | daemon poll |
| `zoxide_cap` | `40` | zoxide items when query empty |
| `max_show` | `12` | visible rows |
| `git_concurrency` | `4` | git enrich workers |
| `proc_cache_ttl` | `"2s"` | pane process detection cache |
| `prune_cutoff` | `"720h"` | stale row prune |
| `icons` | `"auto"` | `auto` \| `nerd` \| `ascii` TUI glyphs |
| `[daemon] autostart` | `true` | picker may start gotomuxd |
| `[daemon] prewarm` | `"auto"` | `auto` (rotational disks) \| `on` \| `off` page-cache warm |
| `[tools] editor/files/git/agent` | — | extra binaries per tool class, e.g. `agent = ["omp"]` |

There are no `GOTOMUX_*` settings variables anymore. Genuinely env-only: `XDG_DATA_HOME` / `XDG_CONFIG_HOME` (locate directories), `EDITOR`/`VISUAL`, diagnostics and test gates (`GOTMUX_TRACE`, `STARTUP_BENCH`, …).

## External deps

`charm.land/bubbletea/v2` + `bubbles/v2` + `lipgloss` (TUI), `junegunn/fzf/src/algo` (fuzzy core, needs `algo.Init` in `main`), `modernc.org/sqlite`, `pressly/goose/v3` (migrations), sqlc generated queries, `zigai/gotmux` v0.5.2 (tmux executor/control/attach), `google/uuid` (UUIDs), `go-shellwords` (launch command argv), `gofrs/flock` (session mutation guard), `shirou/gopsutil/v4` (freeze cmd detection), `richardwooding/projectdetect`, `epilande/go-devicons`, `BurntSushi/toml` (config file). Runtime: `tmux` 3.8+ required, `zoxide` optional.

Tmux access is centralized in `internal/tmux/executor.go` and `internal/tmux/control.go` using pinned gotmux. The daemon attaches only to the hidden session and never starts the server. `internal/tmuxlayout` remains application-owned because the available library does not preserve gotomux's stable pane-slot layout contract (JSON layout slot binding requires tmux 3.8+). The product requires tmux 3.8 or newer.
