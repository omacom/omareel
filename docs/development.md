# Development

Reel is a Go engine plus an Omarchy QML plugin. The plugin ships a prebuilt
engine, so a normal install does not need Go.

## Layout

- `recorder/` — the Go engine module: `go.mod`, `go.sum`, `cmd/reel/main.go`, and
  `internal/`. `main.go` wires every CLI slice explicitly.
- `editor/` — the native Qt editor and the bundle contract. The Rust crates
  under `editor/crates/` own `project.json`, the editor, and export; the QML and
  C++ above them are the editor window. `editor/bin/build` builds it.
- `recorder/internal/bundle/` — the recorder's `.reel` bundle writer: `capture.json`,
  `input.jsonl`, the first-frame marker, and the camera track.
- `recorder/internal/platform/` — shared infrastructure: paths, exec, JSON, ffmpeg, theme.
- `recorder/internal/config/` — the settings document and its service.
- `recorder/internal/state/` — recorder state and the quarantine ledger.
- `recorder/internal/capture/` — geometry, monitors, clients, and target normalization.
- `recorder/internal/motion/` — pure springs, samples, and activity math.
- `recorder/internal/project/` — legacy MP4 project sidecars and capture metadata.
- `recorder/internal/media/` — share presets and preview frames.
- `recorder/internal/history/` — save jobs, recent takes, trash, and rename.
- `recorder/internal/zoom/` — live zoom and recording zoom.
- `recorder/internal/telemetry/` — pointer telemetry capture, parsing, and storage.
- `recorder/internal/process/` — child-process supervision and capture readiness.
- `recorder/internal/webcam/` — the live preview stream and camera device list.
- `recorder/internal/save/` — the bundle save pass. The editor renders a video when the user exports.
- `recorder/internal/recorder/` — start/stop, capture process, encoder, audio, and target.
- `recorder/internal/status/` — the status document and state recovery.
- `qml/Panel.qml`, `qml/GuardedInput.qml`, `qml/CarryStart.qml`, `qml/Service.qml`,
  and `qml/Model.js` —
  the bar widget, bounded-paste text field, background service, and pure
  JavaScript helpers.
- `bin/reel-native` — the committed static linux/amd64 engine.
- `bin/reel-native.fingerprint` — source fingerprint for the local hook.
- `scripts/refresh-dist` — rebuilds the committed engine from this tree.
- `bin/clipboard` — the bounded clipboard reader used by the name fields.
- `THIRD-PARTY.md` and `licenses/` — third-party notices for the engine and
  editor.
- `scripts/` — `check`, `refresh-dist`, `lint-qml`, `test-qml`, and the
  installer regression test. These are development-only and are not installed.
- `qml/tests/` — QML tests for the UI helpers.

The engine is split into vertical slices under `recorder/internal/`.
`recorder/internal/platform` holds shared infrastructure. Each feature slice
owns its document or repository and its service as files, not as layer
packages. `recorder/cmd/reel/main.go` is the composition root: `main` owns the process boundary and `run` binds
every slice explicitly and executes the command tree. The CLI owns the Cobra
controllers that drive the slices. Slices receive their sibling slices through
their constructors; they never construct each other.

`main` owns signal handling and the exit status. The first SIGINT,
SIGTERM, or SIGHUP cancels the command: a take in progress is saved through
the normal stop path, an arming take is cancelled, and ffmpeg work dies with
the context. A second signal exits immediately. Status `0` means success,
`130` means cancellation, and `1` is an error. `reel export` and `reel probe`
forward to the editor binary and preserve its exit status.

```text
recorder/cmd/reel/main.go composition root, signals, exit status
recorder/internal/cli/          root command, result rendering, editor handoff
recorder/internal/editor/       locate and validate the editor binary
recorder/internal/platform/     paths, exec, JSON, ffmpeg, theme, notifications
recorder/internal/config/       settings document and repository
recorder/internal/state/        recorder state and quarantine ledger
recorder/internal/project/      legacy MP4 project sidecars and capture metadata
recorder/internal/capture/      geometry, monitors, clients, target normalization
recorder/internal/motion/       pure springs, samples, activity math
recorder/internal/media/        share presets, previews, export variants
recorder/internal/history/      save jobs, recent takes, trash, rename
recorder/internal/zoom/         live zoom, recording zoom
recorder/internal/telemetry/    pointer telemetry capture, parsing, storage
recorder/internal/process/      child-process supervision and capture readiness
recorder/internal/webcam/       live preview stream and camera device list
recorder/internal/save/         bundle save pass and background editor render
recorder/internal/recorder/     start/stop, capture process, encoder, audio, target
recorder/internal/status/       status document and state recovery
recorder/internal/doctor/       diagnostics, output folder, audio device list
```

Do not add `controller`/`service`/`repo` layer packages.

The documents the engine reads and writes are typed: `Settings`, `TakeState`
(with a `Status` enum), `Job`, and `LastTake`. Each keeps unknown fields in an
`Extra` map, so a hand-edited or newer document survives a load and save. Add a
field to the struct and tag it; do not reach for `map[string]any`.


## Build and test

The Go toolchain is pinned by `mise.toml`; `recorder/go.mod` records the same
language version. Run `mise install` once, then the commands below use the pinned
toolchain. The shipped build is static for linux/amd64 and needs no C toolchain.

```sh
mise install
(cd recorder && go build ./cmd/reel)
scripts/check
```

The public CLI is `reel`: `reel edit`, `reel export`, and `reel probe` forward
to the editor package's internal Qt binary under `lib/reel`; `reel edit` with
no bundle and the generated desktop entry open the empty editor window. The editor's
own tests and build:

```sh
cd editor
cargo test --workspace --exclude reel_qt
./bin/build            # needs corrosion, cmake, ninja, and Qt 6
./bin/test             # ctest, including the golden corpus
```

The editor keeps its own contract docs under `editor/docs/`: `SPEC.md`,
`USAGE.md`, `feature-parity.md`, and `rust-migration.md`. The editor's README is
[`editor/README.md`](../editor/README.md).

Without mise activation, prefix the Go commands with `mise exec --`.

`(cd recorder && go build ./cmd/reel)` builds a host binary for local work.
`scripts/check` is the single check list CI runs:

```sh
(cd recorder && gofmt -l cmd internal)
(cd recorder && go vet ./...)
(cd recorder && go test -race ./... -count=1)
shellcheck -x install.sh bin/configure bin/uninstall bin/reel bin/clipboard \
  scripts/check scripts/refresh-dist scripts/lint-qml scripts/test-qml \
  scripts/install.test.sh
bash scripts/install.test.sh
scripts/lint-qml
scripts/test-qml
omarchy plugin validate .
scripts/refresh-dist --print-fingerprint
```

Steps that need a tool the host lacks skip with a message. `scripts/lint-qml`
checks QML syntax; unresolved Omarchy imports are expected outside the shell.
`scripts/test-qml` runs the QML tests in `qml/tests/` offscreen.
`scripts/install.test.sh` exercises the installer. The Qt/ctest editor suite
runs inside `scripts/check` when `editor/build` is configured (or when
`REEL_EDITOR_BUILD_DIR` names another configured build directory); otherwise
that step is skipped with a message.

CI is one workflow. [`.github/workflows/build.yml`](../.github/workflows/build.yml)
runs the `check` job above, then the `package` job, which builds the editor's
Arch package on x86_64 and aarch64 and runs `./bin/test` against the packaged
binary. A change to either half is green only when both jobs pass.

## Shipped engine

Run this before committing an engine change:

```sh
scripts/refresh-dist
```

It builds `recorder/cmd/reel` for linux/amd64 with `CGO_ENABLED=0`, copies the
binary to `bin/reel-native`, writes a source fingerprint, and prints its
version.
Commit both files with the source change. On aarch64 pass `--arch arm64` to
build the host engine (`--arch arm64` also cross-builds on x86_64 without
running the result).

CI is the byte-level authority. It rebuilds the committed engine on its pinned
Go toolchain and fails unless the rebuilt bytes are identical to
`bin/reel-native`. The workflow records the engine SHA-256 in the job
summary, so the shipped binary has a public reproducibility witness tied to the
commit. If a local build differs from the CI build, download the `reel-engine`
artifact from that CI run and commit it.

`-trimpath` and an empty linker build id normalize the paths and build metadata.
The static build does not depend on the host libc.

The committed engine targets linux/amd64. On another architecture, run
`scripts/refresh-dist --arch arm64` to build `recorder/cmd/reel` for the host,
then run `./install.sh`.
