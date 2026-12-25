# Reel

Reel is a native screen recorder and editor for Omarchy and Hyprland. Its
recorder lives in the Omarchy bar: open the panel, pick a window, monitor, or
area, and capture a cursor-free take. Pointer and keyboard activity are stored
beside the capture, and the Qt editor renders a smooth synthetic cursor, click
ring, rounded framing, backgrounds, and automatic cursor-following zooms.
Finished projects export to MP4 or GIF.

![Reel panel](preview.png)

## Recorder

The recorder is Reel's bar widget and its Go engine. The bar mark shows resting,
recording, paused, saving, and replay-armed states. Click it to open the compact
panel: the Recording page holds Record/Stop and Pause controls, the capture
preview, and settings for audio, capture, effects, replay, devices, and
saving; the History page lists each recording once, with its preview, rendered
format tags, and actions to play, edit, rename, delete, copy the path, share
directly with LocalSend, or drag the saved video into another app. The panel follows the
active Omarchy theme and is designed to be driven from the keyboard.

Recording starts from the panel or `reel start`, using Omarchy's picker for a
window, monitor, or selected area. `Shift+R` skips the picker and records the
focused monitor immediately. An optional countdown runs before capture, and GPU
takes can be paused and resumed. Desktop audio, microphone audio, the webcam
corner, live manual zoom, and the optional rolling replay buffer are all
recorded into a `.reel` bundle under `~/Videos/reel`. The recorder keeps the
pointer out of the captured frames, stores pointer, click, scroll, and shortcut
telemetry beside them, and hands the bundle to the editor for rendering and
export. Reel falls back to the CPU `wf-recorder` path when
`gpu-screen-recorder` is unavailable; pause, portal capture, resolution limits,
and the replay buffer need the GPU recorder.

## Features

- Bar panel recording with window, monitor, or area selection, an optional
  countdown, pause/resume on GPU takes, and a keyboard-first settings and history
  interface.
- Optional replay buffer: keep the last 15s–1h of the focused monitor in RAM or
  on disk, then save it as a take. Its frame rate follows the recording by
  default or can be pinned to 30, 60, or 120 fps.
- Optional desktop and microphone audio in a single compatible audio track.
- Live manual zoom during a take with touchpad pinch, `Ctrl+Alt` shortcuts, or
  `Ctrl+Scroll`. The capture stays at 1× and the editor applies the recorded zoom
  intervals non-destructively.
- Non-destructive clip trimming, splitting, speed changes, inserted videos, and
  timeline zoom editing.
- Rubber-band multi-selection for zoom blocks, with grouped movement and
  deletion.
- Omarchy wallpaper and live accent-color integration.
- Omarchy cursor sets: Kite, Arcade, and Adwaita, following the active theme's
  cursor colors, alongside Light arrow, Dark arrow, Dot, and Hand. Synthetic
  cursor smoothing, click rings (Circle or None), idle hiding, and
  cursor-following automatic click zooms. Saved takes start with just the
  capture, manual zoom, and cursor; click effects, click sound, Omarchy-only
  shortcut pills, backgrounds, and the camera bubble are added in the editor.
- Aspect presets, padding, rounded corners, inset borders, and configurable
  shadows.
- Camera rotation, horizontal flip, layouts, independent shadow/border styling,
  and 720p/1080p capture.
- Hardware-accelerated MP4 export with CPU fallback, plus GIF export.
- Share rendered takes directly through LocalSend, or drag the video into another
  app or monitor.
- Self-contained `.reel` project bundles that preserve the source capture,
  telemetry, and editor state. A take saves as the bundle; open it in the
  editor to render and export an MP4.
- Legacy `.omareel` and `.omarecord` bundles remain editable, and old settings
  and recordings folders migrate on first use.

## Install

Install the recorder and panel plugin from this repository:

```sh
omarchy plugin add https://github.com/omacom/reel --enable
```

The plugin's installer also installs the editor package when it is missing,
checks the recorder dependencies, and offers optional Hyprland shortcuts. To
install the editor package separately:

```sh
omarchy-pkg-add reel
```

From a checkout, run the plugin installer directly:

```sh
./install.sh
```

Pass `--yes` to accept the shortcut prompt and `--no-binds` to skip adding
shortcuts. `gifsicle` is optional and can be installed for additional GIF
optimization.

To build and install the editor from a checkout on Arch Linux:

```sh
cd editor
./bin/build
./bin/install
```

The editor package also ships the Hyprland capture plugin manual zoom needs,
built for the machine's Hyprland commit. Rebuild the package after a Hyprland
upgrade so the plugin matches.

## Usage

Click the Reel mark in the bar to open the panel, or use the `reel` CLI:

```sh
reel start
reel toggle
reel stop
reel edit ~/Videos/reel/Recording.reel
reel export Recording.reel -o recording.mp4
reel probe Recording.reel
reel replay start --seconds 30
reel replay save
reel --help
```

Run `reel edit` with no bundle to open the empty editor window. Run `reel
doctor` to check the capture tools, editor, and optional plugins.

### Stopping a recording

While recording, use any of these stop paths:

- Click **Stop** in the panel.
- Press `r` in the panel.
- Run `reel stop` or `reel toggle` from the CLI or a keybind.
- Run `reel stop --discard` to stop and permanently discard the take.

Open the panel from the Reel bar mark: left-click toggles it, right-click starts
or pauses a take (or saves the replay buffer while it is armed), and middle-click
opens the recordings folder. Press `p` or run `reel pause` / `reel resume` to
pause and resume a GPU take. The bar mark and panel reflect the recording,
paused, saving, and finalizing states.

### Editor shortcuts

| Key | Action |
| --- | --- |
| `Space` | Play or pause |
| `Left` / `Right` | Step one frame |
| `Shift+Left` / `Shift+Right` | Seek one second |
| `S` | Split the selected clip at the playhead |
| `Z` | Add a zoom at the playhead |
| `I` | Insert a video at the playhead |
| `Delete` | Delete the selected time range, zoom, or clip |
| `Ctrl+Z` / `Ctrl+Shift+Z` | Undo / redo |
| `Ctrl+S` | Save now |
| `Ctrl+E` | Open export |

## Bundle format

A `.reel` bundle is a directory. `screen.mp4` is the cursor-free source
recording; `screen.mp4.ts` anchors input timestamps to the first video frame;
`capture.json` describes the capture and its output preset; `input.jsonl` stores
pointer, button, scroll, and key events (keyboard shortcuts and non-text keys
only: plain typing is never recorded); `project.json` contains non-destructive
editor choices; and `thumb.jpg` is the preview. A take with a webcam corner also
carries `camera.mp4`, and inserted clips live under `media/`. Moving the whole
directory preserves the editable project.

## Troubleshooting

Pointer clicks and keys require membership in the `input` group. Check the
current login with:

```sh
id -nG | grep input
```

If the group was added recently, log out and back in. Recording continues
without click and key data when input devices cannot be opened.

If capture fails, run `reel doctor` to check `gpu-screen-recorder`,
`wf-recorder`, `ffmpeg`, the editor, and the capture plugin. The recorder and
save-pass log is at `$XDG_RUNTIME_DIR/reel/reel.log` (or under
`~/.local/state/omarchy/reel/run/reel.log` when `XDG_RUNTIME_DIR` is unset). See
[docs/reference.md](docs/reference.md) for the full CLI, settings, runtime
files, and troubleshooting reference.

## Development

The recorder engine and Omarchy panel are Go and QML in
[`recorder/`](recorder/) and [`qml/`](qml/); the editor is a Rust core with a
Qt/QML front end under [`editor/`](editor/). Build and test from the repository
root:

```sh
mise install
(cd recorder && go build ./cmd/reel)
scripts/check
```

The Go module lives in `recorder/`, and its version is pinned in `mise.toml`;
without mise activation, prefix the Go commands with `mise exec --`. The plugin
ships a prebuilt `bin/reel-native`, so users do not need a Go toolchain.

Building the editor needs Rust (`rust` and `corrosion` on Arch), Qt 6, CMake,
and Ninja:

```sh
cd editor
./bin/build
./bin/test
```

The editor's Rust crates live under [`editor/crates/`](editor/crates/):
`reel_core` owns the bundle, project, motion, and export logic, and `reel_qt`
exposes it to Qt Quick through CXX-Qt. The engineering contract is in
[editor/docs/SPEC.md](editor/docs/SPEC.md), editor usage in
[editor/docs/USAGE.md](editor/docs/USAGE.md), and the interface design system in
[docs/design.md](docs/design.md). CI definitions are in
`.github/workflows/build.yml`.
