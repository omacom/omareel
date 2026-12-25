# Agent guide

This is the project guide for coding agents. It lives here instead of a root
`CLAUDE.md`/`AGENTS.md` because the plugin repository is copied verbatim into
the Omarchy plugin directory at install time; agent instruction files must not
be auto-activated in the shipped tree. Point an agent at this file explicitly.

Reel is an Omarchy bar plugin for screen recording (`io.github.omacom.reel`): a QML bar widget and panel backed by a static Go engine in `recorder/cmd/reel` and `recorder/internal/`. The panel starts, pauses, discards, and manages takes; the engine owns capture, finalize, config, and state.

This repo is the plugin root. `omarchy plugin add` clones it directly into `~/.config/omarchy/plugins/io.github.omacom.reel/`, so `manifest.json`, `install.sh`, `LICENSE`, `README.md`, `preview.png`, and `bin/` must stay at the repo root. The QML and its JavaScript live together in `qml/`; the manifest entry points are relative paths into that folder.

## Read these first

| File                | What it is                                                                             | When to read it                             |
| ------------------- | -------------------------------------------------------------------------------------- | ------------------------------------------- |
| `docs/design.md`    | **The design system.** Tokens, layout, panel anatomy, motion, copy, interaction rules. | Before any panel or visual change           |
| `docs/reference.md` | CLI, config keys, capture behavior, save pass, troubleshooting.                        | Before changing engine behavior or settings |
| `README.md`         | User-facing features, shortcuts, install, marketplace copy.                            | Before changing a user-visible feature      |
| `manifest.json`     | Plugin id, kinds, settings schema, defaults.                                           | Before adding or changing a setting         |

## Omarchy skills

Load only the skill matching your current task before touching code (do not load all of them). If your agent has no skill loader, read `~/.local/share/octomarchy/skills/<name>/SKILL.md` if present locally.

| Area                                              | Skill                  |
| ------------------------------------------------- | ---------------------- |
| Plugin manifest, kinds, entry points, marketplace | `omarchy-plugins`      |
| Omarchy CLI, themes, bar layout, user config      | `omarchy-system`       |
| QML, Quickshell, bar widgets, services            | `qml-quickshell`       |
| Panel and bar UI, spacing, states, motion         | `ui-ux`                |
| Hyprland binds, window rules, monitors            | `hyprland`             |
| JavaScript modules next to QML                    | `javascript-qml`       |
| Marketplace security review                       | `plugin-security`      |
| GitHub, PRs, marketplace issue workflow           | `github`               |
| Branches, commits, plugin updates                 | `git-workflow`         |
| Small diffs, validation, definition of done       | `software-engineering` |

## Architecture: an Omarchy bar plugin

Reel runs **inside `omarchy-shell`**, Omarchy's long-lived Quickshell process, as
the plugin `io.github.omacom.reel`. It has two entry points: `qml/Panel.qml` (kind
`bar-widget`) and `qml/Service.qml` (kind `service`). `qml/Panel.qml` extends `qs.Ui`'s
`Panel`, so the shell owns the window, summon/hide, and key handling; the panel
is not an app of its own.

QML and the engine talk over **process boundaries**. `qml/Service.qml` runs
`reel status --json` and `reel recent --json --limit 20` on a timer through
Quickshell `Process`, which keeps the bar timer honest while the panel is closed.
The CLI owns the recording; QML only drives it and reads state.

The only socket is the engine's: `$XDG_RUNTIME_DIR/reel/recorder.sock`, which
`reel` uses to drive `gpu-screen-recorder` for pause/resume and live zoom. QML
never opens it.

```text
bar widget / panel    qml/Panel.qml + qs.Ui Panel + qs.Commons
        │  Quickshell Process: reel <command> --json   (no socket on this hop)
        ▼
bin/reel wrapper → bin/reel-native   (Go engine, recorder/cmd/reel + recorder/internal/)
        │  Unix socket: $XDG_RUNTIME_DIR/reel/recorder.sock
        ▼
gpu-screen-recorder / wf-recorder / ffmpeg   (capture, then finalize save pass)
        │
        └── config   ~/.config/omarchy/reel.json
            runtime  $XDG_RUNTIME_DIR/reel/{state.json,saves/,reel.log,recorder.sock}
            takes    output dir
```

**Keep dependencies near zero:** QML, plain JS, and the shipped Go engine,
using only what Omarchy already ships (Quickshell, Qt, bash,
`gpu-screen-recorder` or its `wf-recorder` CPU fallback, `ffmpeg`). No new QML
import, Node runtime, npm package, or native module without asking first.

**Replacement bars:** the stock Omarchy bar gives a widget the live service. A
replacement bar (Station, for example) gives it a service-less facade whose
`bar.shell.serviceFor()` always returns `null`. `qml/Service.qml` publishes a live
reader and a closed action list through `qml/Bridge.js`, and `qml/Panel.qml` falls back
to it when `bar.shell.serviceFor()` returns nothing. Import `Bridge.js` at the
top level of both entry points; importing it from a nested QML type creates a
second `.pragma library` instance with no publisher.

To learn the host, read the shell's own code in `$OMARCHY_PATH/shell/`
(`/usr/share/omarchy/shell`):

- `shell.qml` — plugin loading, `summon`/`hide`/`toggle`, and the scoped `shell`
  API
- `Ui/Panel.qml`, `Ui/PanelHero.qml`, `Ui/PanelActionButton.qml`,
  `Ui/PanelController.qml` — the base panel Reel extends; read these before
  changing layout or focus behavior
- `plugins/panels/`, `plugins/bar/` — small plugins built the same way, one with
  a bar widget and a panel
- `Commons/{Style,Color,Util}.qml` — tokens; use these instead of a private
  palette
- `default/agents/skills/omarchy/plugins.md` — plugin safety rules; use
  `textFormat: Text.PlainText` for any dynamic text

Rules that follow from this:

- **State & paths:** user config lives in `~/.config/omarchy/reel.json`; runtime
  state, the recorder socket, and logs live under `$XDG_RUNTIME_DIR/reel/`.
- **Scope:** the panel owns recording and history; the editor app owns editing
  and export. The Go save pass publishes the `.reel` bundle and does not render
  it. The editor exports the video.
- **Never block the shell:** QML must survive an engine error. Parse defensively,
  show `lastError`, never wait synchronously on a command.
- **Static binary:** `bin/reel-native` is built by `scripts/refresh-dist` for
  linux/amd64 with `CGO_ENABLED=0`, `-trimpath`, and an empty linker build id
  (`--arch arm64` builds the aarch64 host engine).
  Its fingerprint covers `recorder/go.mod`, `recorder/go.sum`, `mise.toml`,
  `recorder/cmd/`, and `recorder/internal/`; CI verifies exact bytes. Never hand-edit it. The rebuild step is in
  Verification below.

## Repo layout

```text
manifest.json            plugin registration, kinds, settings schema
qml/Panel.qml             bar widget, panel, settings, history, take menu
qml/Service.qml           shell service and history shaping
qml/Bridge.js             service-to-widget bridge for replacement bars
qml/Model.js              pure state and history helpers
qml/Countdown.qml         countdown overlay
qml/GuardedInput.qml      bounded-paste text field
qml/CarryStart.qml        steps the panel aside before a take drag starts
qml/tests/                QML tests for the UI helpers
install.sh               dependency check, editor package, engine install, bar widget, binds
recorder/                Go engine and CLI module: go.mod, go.sum, cmd/, internal/
recorder/cmd/reel/main.go entry point; discovers the layout and wires every slice
recorder/internal/platform/       shared infrastructure: paths, exec, JSON, ffmpeg, theme
recorder/internal/config/         settings document and repository
recorder/internal/state/          recorder state and quarantine ledger
recorder/internal/capture/        geometry, monitors, clients, target normalization
recorder/internal/motion/         pure springs, samples, activity math
recorder/internal/project/        legacy MP4 project sidecars and capture metadata
recorder/internal/media/          share presets and preview frames
recorder/internal/history/        save jobs, recent takes, trash, rename
recorder/internal/zoom/           live zoom and recording zoom
recorder/internal/telemetry/      pointer telemetry capture, parsing, storage
recorder/internal/process/        child-process supervision and capture readiness
recorder/internal/webcam/         live preview stream and camera device list
recorder/internal/save/           bundle save pass
recorder/internal/recorder/       start/stop, capture process, encoder, audio, target
recorder/internal/status/         status document and state recovery
recorder/internal/doctor/         diagnostics, output folder, audio device list
recorder/internal/cli/            root command, slice wiring, result rendering
bin/                     shipped runtime helpers: reel, configure, uninstall, clipboard, binds
scripts/                 development-only: check, check-panel-defaults, install-capture-plugin,
                         refresh-dist, lint-qml, test-qml, install.test.sh
docs/                    design.md (UI system), reference.md (CLI/config), development.md, bindings.md, contributing/agent-guide.md
editor/                  companion Rust + Qt editor: opens, edits, and exports bundles
editor/crates/reel_core/ project.json, cursor path, motion, zoom, export
editor/crates/reel_qt/   CXX-Qt bridge and the editor QML
editor/src/              C++ / QML editor application
preview.png              marketplace preview (shows the panel only)
```

`manifest.json` must stay at the repository root: Omarchy installs the plugin from the git root. The editor is a companion application under `editor/`, not part of the plugin tree.

## Ground rules & hard constraints

1. **Theme is the brand.** Use `Commons.Color.*`, `Style.*`, and `Util.alpha()`. Never add a private palette or hardcoded UI colors.
2. **Fixed frame, moving content.** The primary actions, settings tabs, and footer never scroll; only the page body scrolls.
3. **Panel, manifest, and engine stay in sync.** A new panel row needs a `manifest.json` schema entry and engine support in the same change. Never render a UI row the engine cannot honor. Capture frame rate, resolution, quality, and codec stay engine settings without panel rows; record-cursor has a panel row under Recording → Effects. The editor's export frame rate and size stay in each take's project instead of writing capture settings back.
4. **Pointer behavior is sacred.** The pointer stays visible while recording, and the saved `screen.mp4` is cursor-free: Reel's Hyprland capture plugin keeps the software cursor out of the captured buffers, and the CPU/portal fallback hides it for the whole take. The editor draws the synthetic pointer. Auto zoom, the click ring, and cursor appearance are editor concerns. Manual zoom stays live on screen, but the capture stays at 1× and the recorder writes the intervals as editable manual zooms in `project.json`; the editor applies them and draws the synthetic cursor for the whole take. Older baked takes keep their zoom in `screen.mp4` and the editor shows those intervals read-only.
5. **Zero new heavy dependencies.** Keep the engine static and self-contained. Do not add a large dependency or external runtime dependency without asking first.
6. **No symlinks anywhere.** `omarchy plugin validate .` rejects symlinks inside the plugin tree.
7. **Never edit installed files.** Do not touch `/usr/share/omarchy` or `~/.config/omarchy/plugins/io.github.omacom.reel/` directly. Edit the checkout and run `./install.sh`.
8. **Git & push discipline.** Keep diffs small. Never push, force-push, or rewrite git history unless the user explicitly asks.
9. **Sync docs in the same commit.** Update `docs/design.md` for panel/UI changes, and `docs/reference.md` + `README.md` for CLI, config, or user-facing behavior changes. If docs and code disagree, fix both.

## Security & privacy

- **No shell interpolation:** Never interpolate user text into a shell command or `sh -c`. Pass queries, filenames, paths, and prompts via `stdin` or discrete `argv` elements.
- **Path validation:** Reject empty, `NUL`, and newline values whenever a path is expected.
- **Safe QML text rendering:** Always use `Text.PlainText` for dynamic or user-controlled strings; never use `Text.RichText`.
- **Permissions & network:** Preserve `0700` runtime/preview directory permissions and atomic file writes. No telemetry, analytics, credential handling, or automatic network access.
- **Log & repo hygiene:** Log actions, never payloads, secrets, tokens, or environment dumps. Treat `~/.config/omarchy/reel.json`, recordings, and local notes as private—never commit them or paste them into issues/screenshots.

## Known pitfalls

- **Legacy config keys:** Older `~/.config/omarchy/reel.json` files may contain deprecated keys (`autoZoom`, `zoomOnClicks`, `autoZoomDepth`, `followMouse`, `spotlight`, `mode`). Ignore them silently—do not reuse those key names or delete user data.
- **Countdown quarantine:** Countdown captures are saved as `-untrimmed`. Keep them out of the history model and never trim them in place.
- **QML caching:** Opening the panel alone may serve cached QML. Run `omarchy-restart-shell` (or `./install.sh` when manifest/installer changes) before manual testing.
- **PATH shadowing:** `reel` on `PATH` may point to the installed plugin binary rather than your local build. Verify which binary you are invoking.
- **Single live desktop:** `./install.sh`, `omarchy theme set`, and `omarchy-restart-shell` mutate the live desktop session. Never run them from two checkouts simultaneously.

## Verification & Definition of Done

A change is done only when `scripts/check` passes. It is the single list CI
runs: format, vet, tests, shellcheck, the installer test, QML syntax and tests,
the plugin contract, and the engine fingerprint.

```sh
scripts/check
```

Rebuild the shipped binary when `recorder/cmd/`, `recorder/internal/`,
`recorder/go.mod`, `recorder/go.sum`, or `mise.toml` changed, and commit it with the source:

```sh
scripts/refresh-dist
```

The engine is split into vertical slices under `recorder/internal/`. Shared
infrastructure lives in `recorder/internal/platform`. Each feature slice owns
its repository and service as files, not as layer packages.
`recorder/cmd/reel/main.go` is the composition root: `main` owns signals and the exit status, and `run` binds
every slice explicitly. Slices receive their sibling slices through their
constructors; they never construct each other. `recorder/internal/cli` owns the
Cobra controllers and renders their results. The entry point discovers the
runtime layout, wires the slices, executes the command tree, and maps the
result to an exit status.

Tests must stay off the live desktop. `scripts/test-qml` forces the offscreen Qt
platform, and the test scripts set `REEL_NO_NOTIFY=1` so a failure path cannot
pop a notification. Keep both in any new test path; never let a test open a real
panel or window or call `omarchy-notification-send`.

### Live desktop testing (when UI or shell integration changes)

```sh
# Inspect runtime & CLI state
reel config
reel status
reel config apply '{"cursor":"off"}'

# Capture panel screenshot
omarchy-shell io.github.omacom.reel open
grim /tmp/reel-panel.png
omarchy-shell io.github.omacom.reel close
```

- **Surface coverage:** Test the panel, countdown, history, take menu, and settings tabs when modifying shared row or cursor code.
- **Synthetic input:** Only send keys with `wtype` after confirming the panel has focus; early keystrokes leak into the underlying window.
- **Debugging:** Inspect `$XDG_RUNTIME_DIR/reel/reel.log` and `reel status` if a take or panel state misbehaves.
- **Final report:** Always list files changed, commands run, verification evidence, and any deferred work.

## Commits

Every commit must have a description body, not just a subject line.

Subject: `type(area): summary` (50 characters or less). `type` is one of `feat`,
`fix`, `docs`, `refactor`, `test`, `chore`, `build`. `area` is the part touched:
`panel`, `settings`, `history`, `engine`, `finalize`, `recorder`, `cli`, `dist`,
`docs`, `ci`, `install`, `marketplace`. Then the summary. Body: what was wrong,
what the fix does, and how it was verified (build, tests,
`omarchy plugin validate .`, live panel check).

## Updating

Reel ships with Omarchy and updates through Omarchy's package updates. The panel and CLI do not include a separate self-updater.

## Marketplace

- Required at the repo root: `LICENSE`, `README.md`, `manifest.json`, `preview.png`.
- `preview.png` shows the panel only, not the full desktop.
- `omarchy plugin validate .` must pass, and the tree may hold no symlinks.
- No secrets, logs, recordings, or local config in the committed tree.
- The plugin id is `io.github.omacom.reel`; keep it stable. `install.sh` removes the legacy `io.github.tahadx.reel` plugin through Omarchy (and both `install.sh` and `bin/configure` drop a leftover legacy directory) and rewrites its panel binding.
- Marketplace update verification: `omacom/omarchy-plugin-marketplace#15872`.

## Status

- **Shipped:** settings pages (Recording, History), fixed tab strip, countdown quarantine, history actions (edit, rename, trash, copy path), live manual zoom with editable intervals, pause/resume, cursor-free capture, webcam corner overlay, and bar states. Every take is a `.reel` bundle; the editor owns pointer appearance, clicks, keystrokes, framing, and export. The panel and the editor read one `omarchy/reel.json`: the panel owns capture settings (frame rate, resolution, quality, and codec are config keys with no panel rows; record cursor has a row), and the editor shares the cursor, keystroke, and export-quality defaults while keeping each take's export frame rate and size in its project. `reel edit`, `reel export`, and `reel probe` are the public commands that hand a bundle to the editor; the editor package installs its Qt binary under `lib/reel`.
- Migration notes: `recorder/internal/config/legacy.go` fills panel defaults from `~/.config/omareel/settings.json` (and `omarecord/settings.json`); `recorder/internal/migrate.OutputFolder` merges `~/Videos/omareel` and `~/Videos/omarecord` into `~/Videos/reel`; `editor/crates/reel_core` reads `omareel/settings.json` for `outputDir` migration, merges legacy recordings folders on startup, and lists/loads `omareel/presets`; `recorder/internal/process/plugin.go` unloads the old `omareel-capture-exclude` Hyprland plugin before loading the Reel one. The retired `omareel`/`omarecord` commands are not installed.

- **Open:** marketplace update verification at `omacom/omarchy-plugin-marketplace#15872`, pending maintainer review.
