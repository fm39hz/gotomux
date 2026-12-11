# Core architecture review — 2026-12

> Read-only review of the store, domain/template, tmux/daemon, picker,
> reconcile, config and CLI layers, followed by a first hardening pass.
> Every finding below was verified, either by reproducing it or by reading the
> code; findings that were only inferred say so. Line references are as of the
> review and will drift.

## Verdict

The core is sound where it was designed deliberately (Goose + sqlc,
logical-identity baselines, control-mode invariants). It is patchy where one
type or one string carries several meanings. Raw SQL is confined to store
bootstrap (`migration_adoption.go`, pragmas, checkpoint), where sqlc cannot
reach; everything else goes through generated queries.

Six structural causes produce almost every defect found:

| # | Cause | Typical symptom |
|---|---|---|
| R1 | `model.Session` is a universal DTO: desired recipe, observed session, shape, baseline body and edit document | fields lost in hand-written conversions; runtime IDs scrubbed by hand; shape vs preset decided by name prefix |
| R2 | No single identity: name, `LogicalID`, `RuntimeID`, project root and raw path are each used as a key somewhere | usage/pair/kill/delete keyed by name; zoxide deduplicated by name; "same project" computed three ways |
| R3 | Relations live only in code: baseline↔preset, journal↔baseline, sticky↔shape have no FK/CHECK | every delete path must remember its own cleanup; errors swallowed with `_ =` |
| R4 | Stringly contracts | positional tmux formats; tmux errors classified by substring; IPC `Cmd`/`Outcome` literals without a version; `plan_json` decoded in four places with four rule sets; fork/placement keys joined with `|` and `,`; role vocabulary defined in four places |
| R5 | Daemon/standalone parity holds for seed data only | context fallback, telemetry (`Touch`), connect dispatch and config handling differ |
| R6 | Business decisions mixed with side effects | `connectPreset` ~220 lines with `writePolicy` set in six places; reconcile state machine split between `runner` and `template`; `Operation` is a 27-field union |

## Fixed in the first hardening pass

Each fix has a test that fails on the old code.

| Defect | Fix |
|---|---|
| Edit that renames a preset **and** changes its cwd failed with `UNIQUE constraint failed: session.logical_id` (insert before deleting the old name) | `SaveRecipeRevision` deletes the old row first |
| `list-panes -s` without a target lists one session only, so `ActiveCmd` (busy marker) was empty for every other session | `-a` in both `ListLive` and the daemon control query |
| Save/freeze displacing another preset (same root, legacy alias) left its baseline and journals behind | `dropDisplacedPreset`, sparing the saved logical session's own contract |
| `ensureDB`: one failed reopen left the daemon store `nil` forever | nil store is reopened on every poll |
| Zoxide rows deduplicated by name: `~/a/foo` hid `~/b/foo` | unique per project root |
| Edit format dropped `StartCmd` (launch args) | `start` key on preset panes |
| Preset named `default`/`shape-*` formatted as a shape and lost its cwd | shape only when there is no cwd |
| Shape mirror ignored `config_dir`; edit printed the default data dir | mirror follows the store's config |
| `proc_cache_ttl` read nowhere; daemon hardcoded git concurrency 8 | both honored |
| `UpsertShapeByID` four statements without a transaction, errors dropped | one transaction, errors returned; dead `PutShape` removed |
| Unknown CLI argument opened the picker | error, exit 2 |
| `findRoot("")` returned `"."` (`Clean` before the empty check) | empty start resolves to cwd |

## Open defects (verified, not yet fixed)

- **Ranking units.** `Item.Recency` mixes unix timestamps (Active, Preset,
  Create) with day-decayed frecency (≤ ~1e7) and zoxide list indexes. Frecency
  can therefore never reorder Active/Preset rows. Needs a decision (below).
- **Create row uses `time.Now()` in `Snapshot`**, a second clock beside
  `env.Now`; ranking ties depend on when within a second the snapshot ran.
- **Telemetry parity.** IPC reports `connect-result` only with a runtime
  identity, so Preset `last_used` (`Touch`) is updated only in standalone mode.
- **IPC context.** Standalone falls back to `CurrentContext` when the session
  id is not in the list; IPC leaves the session empty (no self-filter, no
  pair/transition scores). `FindByID` ignores `ServerKey`.
- **Kind priority defined three times** (`kindRank`, `sourcePriority`, source
  order); the Active/Preset branches of `sourcePriority` are dead because
  `coveredProjects` does that work.
- **Active row path is raw `session_path`**, while Create/Zoxide use the
  project root, so a session started in a subdirectory does not cover its
  project's zoxide row.
- **Config.** Defaults repeated in `defaults()`, `normalize()`, picker and
  `main.go`; `normalize` corrects invalid values silently; `icons = "auto"`
  is an alias of `nerd`; `tmux.CurrentSessionID()` reads `$TMUX` in ~6 places.
- **Root memo** (`project.projectRootMemo`) never expires, so a long-lived
  daemon keeps a stale root after `git init`/removing `.git` (inferred).
- **Zoxide cache never empties**: an empty refresh is indistinguishable from
  "unchanged".
- **Reconcile.** Journal completion is owned by `template`, execution by
  `runner`; `policy` stored both as a column and inside `plan_json` and only
  the JSON copy is checked; `SessionKey` always equals `SessionLogicalID`;
  `findActiveJournal` skips a corrupt `plan_json` instead of reporting it;
  `PlanResult` fields have no JSON tags, so a Go rename silently breaks stored
  plans; exact rebuild kills windows by session *name*
  (`runner/exact.go`), unlike every other op.
- **Role vocabulary** in `toolclass.ClassLabel`, `toolclass.ChromeRole`,
  `classify.WindowRole`, `template/shape.go`; `ChromeRole` returns the agent
  binary where the others return `"agent"`; `WindowRoleVersion` does not move
  when `toolclass` changes.
- **Store.** Deferred transactions (`BEGIN`) risk `SQLITE_BUSY` between the
  daemon and the CLI; pragmas are applied with `db.Exec` on one connection
  instead of the DSN; schema is declared twice (migrations and
  `detectSchemaVersion`); `sql.ErrNoRows` handled differently per method;
  `Storer` has ~65 methods across recipes, telemetry and caches.
- **Inferred, not reproduced:** a picker on a non-default tmux socket receiving
  the default server's data from the daemon; `Reconnect` holding its lock
  without a timeout.

## Decisions needed before the next phase

1. **Shape key: class or tool?** `ShapeKey` hashes tool *classes*, so
   `helix+yazi` and `nvim+yazi` are one shape and the later save overwrites
   the earlier. The code comment says this is intended; AGENTS.md describes
   shapes by tool.
2. **Ranking semantics.** Separate `Recency` (when) from `Frecency` (how
   often), or normalize both to one scale.
3. **Telemetry key.** Moving usage/pair/transition from name to logical or
   project identity needs a data migration.

## Roadmap

1. **Persistence integrity (R3).** One owner for recipe lifecycle cleanup;
   `store.ErrNotFound`; `BEGIN IMMEDIATE` and pragmas in the DSN; split
   `Storer` into recipe, telemetry and cache interfaces.
2. **Typed contracts (R4, R5).** One tmux schema (format and parser together,
   joined on `session_id`); IPC command/outcome constants with a protocol
   version; typed `ShapeID`/`Split`/`Role`; JSON tags on `PlanResult`; one
   connect dispatch shared by both run modes.
3. **Domain split (R1, R2, R6).** `Recipe`/`Observed`/`Shape` instead of
   `Session`; a pure `planConnect` that returns a decision before anything
   runs; a single identity key for telemetry and dedup.
