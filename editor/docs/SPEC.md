# reel editor — engineering spec

The native editor for Reel's `.reel` bundles. It renders a beautiful video from a recording:
padded/rounded frame on a background, a smooth synthetic cursor, a click ring, and animated
zoom-ins that follow the cursor. Exports MP4 or GIF.

Recording is owned by the Reel panel and the repository's Go engine (`reel start`). This
document is the editor's contract: it opens, edits, and exports the bundle the panel wrote.
The editor never starts a capture.

This document is the frozen contract. Implementation runs are scoped to it.

## 0. Stack and non-negotiables

- **Language/UI:** C++17, Qt 6.11 (Quick/QML, Controls Material dark, Multimedia, Effects,
  Svg). Same stack as omacut/omasnap so it feels native on Omarchy. Build with **CMake + Ninja**.
  The recorder's `reel` binary owns recording and the public CLI; `reel edit`,
  `reel export`, and `reel probe` hand bundles to the editor package's internal Qt
  binary installed under `lib/reel`. `reel edit` with no bundle opens the empty
  editor window for the desktop entry.
- **Capture:** the panel's Go recorder owns `screen.mp4`; normal takes are cursor-free, while saved replays keep the compositor pointer because they have no pointer log.
  The editor reads the finished file and never opens a capture session.
- **Input:** the panel writes `input.jsonl` from evdev and its pointer telemetry. The editor
  only reads it.
- **Encode/decode:** `ffmpeg`/`ffprobe` subprocesses, plus FFmpeg's libraries opened at
  runtime (`csrc/media.c`, `ffmpeg_dl.h`). Never link libav.
- **Time base:** all recorded events carry `CLOCK_MONOTONIC` microseconds. The panel writes
  `<out>.mp4.ts` with `monotonic_microsec realtime_microsec` of the first frame. Video time
  `t = (event_us - first_frame_us) / 1e6`.
- **Coordinates:** `capture.json` stores the logical region and scale. The panel already
  converted `input.jsonl` to video-pixel space; the editor reads that space directly.
- **Theme:** read Omarchy accent like omacut: `~/.local/state/omarchy/current/theme/colors.toml`
  keys `accent`, `background`, `foreground` etc. Watch for changes (symlink swap). Fallback
  accent `#7aa2f7`.
- Runtime deps: `ffmpeg`, `hyprctl` (workspace placement), `omarchy-notification-send`
  (optional). Build deps: qt6-base, qt6-declarative, qt6-multimedia, qt6-svg,
  qt6-shadertools, hyprland (plugin headers), libdrm, cmake, ninja.

## 1. CLI

```
reel edit [bundle.reel]    # open a bundle, or the empty editor window
reel export <bundle> -o out.mp4|out.gif [--fps] [--width] [--quality] [--gif-fps] [--gif-width] [--timing]
reel probe <bundle>        # print json summary (duration, samples, clicks, zooms)

The editor package installs its Qt executable under `lib/reel/reel-editor`;
it is invoked by these `reel` commands and is not a public command itself.
```

Compatibility is intentionally narrow: first-run settings are copied from the legacy config
directory and legacy bundle directories remain readable. The editor rejects `record`; use the
Reel panel or the root `reel start` commands.

The panel's Go recorder owns the take lifecycle, the capture process, the camera track, and
the save pass. The editor opens the finished bundle; it never starts or stops a capture.

## 2. Bundle format (`Name.reel/` directory)

```
screen.mp4          raw capture (no cursor); each frame at its capture time on the 1/fps grid
screen.mp4.ts       first-frame timestamps
camera.mp4          optional webcam capture, without audio
camera.mp4.ts       webcam first-frame timestamps
capture.json        { "version":1, "backend":"ext-image-copy-capture", "fps":60,
                      "width":3840, "height":2160,
                      "region":{"x":1600,"y":0,"w":2400,"h":1350},   # logical
                      "scale":1.6, "monitor":"DP-3", "first_frame_us":182833061901,
                      "started_us":..., "stopped_us":..., "audio":{"desktop":false,"mic":false},
                      "manual_zoom":true,   # optional: source was recorded while zoomed
                      "auto_zoom":false,    # legacy flag; new takes false, old ones may be true
                      "quality":"very_high",         # optional: capture level at record time
                      "resolution":"0x0",            # optional: capture resolution cap, 0x0 = native
                      "exportQuality":"social" }     # optional: export quality preset frozen with the take
input.jsonl         one event per line, monotonic us, already converted to VIDEO PIXEL coords:
                    {"t":123456,"k":"m","x":1204.8,"y":301.2}          move sample
                    {"t":...,"k":"d","b":"left"|"right"|"middle","x":..,"y":..}   button down
                    {"t":...,"k":"u","b":"left",...}                            button up
                    {"t":...,"k":"s","dx":0,"dy":-1,"x":..,"y":..}                 scroll (wheel steps)
                    {"t":...,"k":"kd","code":16,"name":"KEY_Q","label":"A","mods":["ctrl"]}   key down
                    {"t":...,"k":"ku","code":16}
                    {"t":...,"k":"v","version":2,"visible":false}                  source pointer visibility
project.json        editor state, see §3. Created on first open with defaults; click zooms are added with Regenerate zooms.
                    A manual-zoom take comes with one written by the recorder: its
                    zooms are marked "manual":true and are editable. Older takes may
                    mark them "baked":true because screen.mp4 already contains the
                    zoom; the editor shows those but does not apply them. Cursor,
                    keystroke, and export-quality defaults come from the recorder's
                    $XDG_CONFIG_HOME/omarchy/reel.json; editing them writes back there.
                    Export frame rate and size stay in this project.
                    A take recorded with an output preset starts its export dialog
                    from its captured frame rate and size and its export quality; the
                    export dialog still offers the full standard frame rates and
                    sizes. Values are frozen in capture.json (or in the
                    recorder-written project.json) so opening a take later does not
                    borrow the panel's current settings.
thumb.jpg           first-frame thumbnail for the open window and history.
```

`manual_zoom` marks a capture taken with the live compositor zoom (Reel's manual zoom). The
live display zooms, but the capture mirror stays at 1×; Reel's Hyprland capture plugin keeps the
compositor's software pointer out of the captured buffers and copies the unzoomed scene, and the
rigid camera pins the point under the pointer to the crop centre (clamped at the monitor edges),
so `input.jsonl` points stay in that video-pixel space. The recorder writes `project.json` with the zoom intervals as editable manual
zooms; with the follow camera it also writes `"manualZoomRigid":true`, and the editor pins each
recorded pointer to the frame centre. The editor applies the intervals, so they can be moved,
resized, or removed, and draws the synthetic cursor for the whole take. Older takes may mark the
intervals `"baked":true`; their `screen.mp4` already contains the zoom, so the editor shows them
but skips them in the zoom evaluator. Omitted or false means the source is 1×. `auto_zoom` is a
legacy flag: new takes record false so they open without click zooms, while old bundles with true
(or without the key) still generate click zooms on first open; the Zoom panel's **Regenerate
zooms** action builds them on demand.

`t` in input.jsonl is **raw monotonic us**; the reader subtracts `first_frame_us`. Device events
carry the kernel's own `CLOCK_MONOTONIC` time of the event, not the time it was read. The recorder
anchors the source pointer's visibility (`v`) at the first frame; the editor hides the
synthetic cursor while `visible` is false, so games and other clients that hide the pointer never
get a floating cursor in the take. Hyprland's own `cursor:hide_on_key_press` and
`cursor:inactive_timeout` are not recorded as hidden; idle hiding comes only from the project's
`hideWhenIdleMs` (off by default). Unversioned `v` events from older logs followed Hyprland's own
hide conditions too, so the editor reads them as visible; logs without visibility events also keep
the pointer visible.
A bundle with no pointer events at all (a replay, or a take whose input devices were unreadable)
also gets no synthetic cursor.

Keys are only bound Hyprland/Omarchy shortcuts: modifier keys and the key of a bind from
`hyprctl binds -j` (matching keysym names on the active layout, or the physical key for `code:N`
binds). Application shortcuts, plain typing, Shift+letter included, and unbound special keys are
dropped when read and never reach the bundle, so passwords typed while recording are not saved; a
key up is kept only after its key down was. `code` and `name` are the evdev scancode and its
libevdev name (a US key); `label` is what the main keyboard's active Hyprland layout prints on the
key at its base level (AZERTY's `KEY_Q` is "A"), following Hyprland's layout switches, so keycode
binds show printed symbols such as `^` on JIS/German. What is
typing is decided by every keyboard's keymap Hyprland lists, all their layouts at once: a key is
typing if it types or picks text in any of them, and a modifier only if it is that modifier in
all of them (Right Alt in "us,fr" is neither Alt nor a shortcut). When Hyprland does not list its
keyboards or a keymap does not compile, nothing is labelled and the US names decide, with Right
Alt as AltGr. Events read together from several devices are handled in time order, and a
`SYN_DROPPED` resync is read so lost key releases are not missed. Older bundles may have plain
typing and no `label`; the keystroke overlay hides their typing and names keys by `name`, and
takes their "alt" as Alt only while Left Alt is down (the old recorder named AltGr "alt" too).
Move samples before the first frame or after stop are still stored (trimmed on load).

### Webcam track

The panel records the optional webcam as `camera.mp4` beside the screen, so the editor places
and styles the bubble itself. `capture.json.camera` carries the device, dimensions, frame
rate, first-frame timestamp, rotation, horizontal flip, shape, and radius. Rotation and flip
affect the editor's preview and render; they are not baked into `camera.mp4`. The editor reads
the track; it does not open the camera or record one.

## 3. Project model (`project.json`, version 1)

```jsonc
{
  "version": 1,
  "name": "Spreadsheet Demo",
  "applySharedStyle": true,    // recorder-written project: apply shared cursor/keystroke defaults once
  "manualZoomRigid": true,     // live follow camera: pin recorded manual keyframes to the frame centre
  "aspect": "auto",            // auto | 16:9 | 4:3 | 1:1 | 9:16 | 4:5 | 3:2
  "crop": {"x":0,"y":0,"w":1,"h":1},   // normalized source crop
  "clips": [                   // ordered pieces of the source timeline (trim + split)
    {"id":"c1","in":0.0,"out":12.4,"speed":1.0}
  ],
  "zooms": [                   // in SOURCE time seconds
    {"id":"z1","start":2.1,"end":6.8,"level":2.0,"target":"auto"},        // auto = follow cursor
    {"id":"z2","start":8.0,"end":9.5,"level":1.5,"target":{"x":0.62,"y":0.4}}, // fixed, normalized
    {"id":"m1","start":10.0,"end":12.0,"level":2.0,"target":{"x":0.5,"y":0.5},
     "manual":true,            // live manual zoom: editable, the editor applies it
     "keyframes":[{"t":10.0,"zoom":2.0,"x":0.5,"y":0.5}]}
  ],
  "zoomStyle": {"transitionIn":0.7,"transitionOut":0.7,"easing":"easeInOutCubic",
                "followSmoothing":0.85,"followDeadZone":0.12,"lookahead":0.0},
  "background": {"type":"wallpaper",          // wallpaper | gradient | color | image | none
                 "wallpaper":"omarchy:current" ,       // omarchy:current = theme bg, or file path
                 "gradient":{"angle":135,"stops":[["#ff8a00",0],["#e52e71",1]]},
                 "color":"#1a1b26", "image":null, "blur":0},        // blur 0..100
  "frame": {"padding":0.08,       // fraction of min(outW,outH), 0..0.3
            "radius":12,           // px at 1080p reference, scaled
            "shadow":{"enabled":true,"intensity":0.25,"blur":40,"distance":10,"angle":90},
            "border":{"enabled":false,"width":7,"color":"#000000","alpha":1.0}},
  "cursor": {"visible":true,"size":1.5,"smoothing":0.8,       // 0=raw, 1=very smooth
             "clickEffect":"ripple",      // none | circle (ripple is the default Circle ring)
             "clickShrink":0.85,"hideWhenIdleMs":null,"style":"macos"},
  "audio": {"desktop":true,"mic":true,"volume":1.0},
  "camera": {"enabled":false,"position":"bottom-right","size":0.25,
             "shape":"round",       // round | square | rectangle (the webcam's own aspect)
             "radius":16,           // corners of square and rectangle, px at 1080p reference
             "flipHorizontal":false,"rotation":0,
             "shadow":{"enabled":true,"intensity":0.28,"blur":23,"distance":20,"angle":45},
             "border":{"enabled":true,"width":6,"color":"#ffffff","alpha":0.7},
             "scaleDuringZoom":0.7,
             "offset":{"x":0.035,"y":0.035}},  // gap to the border's outside, × the shorter side
  "export": {"format":"mp4","fps":60,"height":1080,"quality":"social",
             "gif":{"fps":15,"height":480,"quality":"studio","loop":true}}
}
```

Projects before `defaultsVersion` 3 kept the camera's `crop` (square | original) apart from a
`round | rounded | square` shape whose only difference was the corners; loading folds the crop into
`shape` and turns the old sharp `square` into a radius of 0. Before `defaultsVersion` 4 the camera's
`offset` was a fraction of the canvas width (x) and height (y), so the gap at the bottom was smaller
than at the side; untouched old camera shadow, border width, and offset values move to the new
defaults, and the shadow and border stay switched as they were.

Output size: derived from `aspect` + `export.height`; width = height × aspect (round to even).
For `auto`, aspect = cropped source aspect. A new project takes the frame rate and export size
from the take's capture preset, and the export preset from the panel. Changing the export frame
rate or size stays in that bundle's `project.json`; only the export quality preset is written back
to `reel.json` (`exportQuality`).

### Click-zoom generation (on first open for legacy auto-zoom, and via "Regenerate zooms")

Uses the recorder's old timed click camera:

1. Collect left/right click-down events with their video-pixel positions and times inside the
   capture.
2. Cluster clicks within `2.5 s` of the previous click and within `350 px` of the cluster
   centroid. Each cluster is a block: enter at its first click, hold until its last click
   `+ 0.9 s`, target at the cluster centroid.
3. Blocks less than `1.0 s` apart (`next.enter - prev.hold <= 2 * 0.5 s`) share one zoomed
   group and pan between targets when they move more than the pan deadband
   (`min(width, height) / 2 * 0.12`).
4. Each group is one zoom segment of level `2.0`, target `auto`, carrying sparse camera
   keyframes: `1x` at `enter - 0.6 s` (clamped to 0), `2x` at enter, `2x` at hold,
   `1x` at `hold + exit`. `exit` is `1.2 s` for the last group, otherwise
   `clamp((gap - 0.2 s) / 2, 0.5 s, 1.2 s)`.
5. Keyframe interpolation uses the recorder's `spring_ease` (`half-life 0.11 s`, capped
   factor `12`, normalized tail correction). Centers stay clamped inside the frame for the
   current zoom.
6. Key-only sessions (no clicks): no zooms.
7. A project with `baked` manual zooms skips generation: the zoom is already in its
   source video. Clicking **Regenerate zooms** replaces existing automatic or
   editable `manual` zooms with click zooms.

### Zoom evaluation (pure, in `core/`, unit-tested)

Given source time `t`:
- `level(t)`: 1.0 outside segments. Inside `[start, end]`: ease in over `transitionIn` from 1 →
  level, hold, ease out over `transitionOut` to 1. If two segments overlap/abut, cross-fade
  levels (no dip to 1 between). Easing functions: `easeInOutCubic` (default), `easeOutExpo`,
  `linear`.
- `center(t)` (normalized 0..1 in cropped source space):
  - fixed target: the target.
  - auto: `c` follows the **smoothed cursor** with a dead-zone: keep `c` while the cursor is
    within `followDeadZone` (fraction of the visible viewport) of `c`; otherwise move `c`
    toward the cursor with exponential smoothing `followSmoothing` (per-frame alpha derived
    from a time constant so it's fps-independent, tau = 0.25 s at smoothing 0.85, tau→0 at 0).
    Clamp `c` so the viewport `[c - 1/(2z), c + 1/(2z)]` stays inside `[0,1]` on both axes.
  - During the ease-in, the center animates from the frame center toward target with the same
    easing; during ease-out back to frame center.
  - manual: interpolate the recorder's keyframes for the live level and center. The center is
    the raw pointer; with `manualZoomRigid` the editor pins it to the frame centre until the
    view reaches the frame edge, matching Hyprland's attached rigid camera. Editing the segment's level or target clears the
    keyframes and uses the edited value; moving or resizing the segment shifts/scales the
    keyframe times with it.
- Result per frame: `{scale, cx, cy}` in normalized cropped-source space.

### Cursor path (pure, unit-tested)

- Raw samples (video px, video time). Resample to output frame times by linear interpolation.
  Stationary sync samples are kept as hold points so the pointer stays still through idle
  gaps instead of creeping toward the next movement.
- Smoothing: critically damped spring toward the raw position; stiffness from `smoothing`
  (0 → snap, 0.8 → ~90 ms settle, 1.0 → ~200 ms). Never lags more than one frame at speed 0.
  During an editable manual zoom the cursor follows the recorded keyframe pointer directly,
  including a pinch or key pan, because the live camera and pointer are raw; smoothing still
  applies to automatic zooms.
- Clicks: at a down event, scale the cursor to `clickShrink` over 80 ms and back over 160 ms;
  spawn a ripple (circle expanding from 0 → 60 px @1080p ref, fading over 450 ms, accent color).
- `hideWhenIdleMs`: if set and no movement for that long, fade cursor out over 300 ms; fade in
  on movement.
- A project with `manual` zooms applies them and draws the synthetic cursor for the whole
  take. Older `baked` manual zooms already contain the zoom in `screen.mp4`; the editor shows
  the cursor only during those intervals and a 700 ms tail after each one. The same rules apply
  to the preview and the export because both read the motion track.

## 4. Renderer (parity between preview and export)

One QML component `Composition.qml` renders a frame given a `FrameSource` and `time`. It is used
by the editor preview (live) **and** by the exporter (offscreen via `QQuickRenderControl`). Do
not implement two renderers.

Layers (bottom → top):
1. Background: color / gradient / image (cover) with optional blur (`MultiEffect`).
2. Frame: the video rect, positioned with padding, rounded corners (`layer.enabled` + mask or
   `MultiEffect` maskSource), drop shadow (`MultiEffect` shadow).
3. Zoom: the video content and cursor inside the frame are scaled about the zoom center,
   clipped to the fixed frame; the frame shape/border/shadow and background stay static. With
   no background the frame fills the canvas, so the zoom fills the output.
4. Cursor: SVG arrow (ship our own `assets/cursors/arrow.svg`, hotspot (0,0) at the tip);
   Kite, Arcade, and Adwaita styles render Omarchy's cursor shapes in the active theme's
   cursor colors. Size = `24 * cursor.size` px at 1080p ref, scaled with output size.
   Ripple circles.

`FrameSource` is a C++ `QQuickItem` (`QSGSimpleTextureNode`) used by deterministic export frames.
Interactive preview uses the multimedia scene-graph video item directly, with crop and rounded
masking on the GPU. A precise 60 Hz timer samples playback position for composition bindings;
camera correction seeks only when drift exceeds 250 ms.

Exporter pipeline (`crates/reel_qt/cpp/Exporter`, over `crates/reel_core/src/export`):
- Decode: `ffmpeg [-hwaccel cuda] -i screen.mp4 -vf select+fps -f rawvideo -pix_fmt rgba -`
  read frames sequentially for the clip ranges (seek with `-ss` per clip). Tagged files convert
  with their own matrix; untagged recordings are BT.601 (`setparams=colorspace=bt470bg`).
- For each output frame i at output time `T = i / fps`, map to source time via the clip list
  (`speed` respected), set `FrameSource` image, set `time`, render offscreen, `grabToImage`,
  write RGBA to encoder stdin.
- Encode MP4: `ffmpeg -f rawvideo -pix_fmt rgba -s WxH -r fps -i - [audio from screen.mp4 with
  trim/concat filter] -c:v h264_nvenc -preset p5 -cq <q> (fallback libx264 -crf) -pix_fmt yuv420p
  -movflags +faststart out.mp4`. Quality tiers: low/medium/high/best → cq 30/26/22/18.
- Encode GIF: two-pass palette: write frames to a temp raw file, then
  `ffmpeg -i raw -vf "fps,scale,split[a][b];[a]palettegen=stats_mode=diff[p];[b][p]paletteuse=dither=bayer:bayer_scale=5:diff_mode=rectangle" -loop 0 out.gif`.
- Progress callbacks (frames done/total), cancel support.
- Headless `reel export` must work with `QT_QPA_PLATFORM=offscreen` fallback if no Wayland.

## 5. Editor UI (matches the the reference app layout in the reference screenshot)

- Window: dark, `Material.accent` = Omarchy accent. Min 1100×700.
- **Top bar:** project name (editable), undo/redo, "Presets" (save/load style presets to
  `~/.config/reel/presets/*.json`), **Export** button (accent).
- **Center:** preview canvas (Composition, letterboxed, keeps output aspect).
- **Right panel:** icon rail + panel. Sections: Background (Wallpaper | Gradient | Color |
  Image tabs, blur slider), Shape (padding, roundness, shadow, outside border), Cursor (visible, size,
  smoothing, click effect, hide-when-idle), Zoom (default level, transition, follow smoothing,
  regenerate), Audio (desktop/mic toggles, volume), Export (format, fps, size, quality, gif
  opts). Wallpaper tab shows the Omarchy theme backgrounds
  (`~/.local/state/omarchy/current/theme/backgrounds/*`) as thumbnails plus "Pick file…".
- **Bottom toolbar:** aspect dropdown (Auto, Wide 16:9, 4:3, Square, Vertical 9:16, 4:5, 3:2),
  Crop toggle (drag handles on preview), transport (⏮ ▶/⏸ ⏭), split (scissors) at playhead,
  timeline zoom slider.
- **Timeline:** ruler; **Clip track** (source-frame thumbnails), trim handles at both
  ends, split at playhead creates two clips, delete selected clip, drag clip edges; **Zoom
  track** (blue blocks labelled "Zoom 2x · Auto"), drag to move, drag edges to resize, click to
  select → inspector shows level (1.25/1.5/2/2.5/3/4) and target (Auto / pick point on
  preview), delete key removes, double-click empty area adds a zoom of up to 2 s there, fitted
  before the next zoom (at least 1 s; zooms never overlap) and selected.
  Either wheel axis zooms around the pointer from fit-to-view to 16×; right-button drag pans.
  The 12 px scrollbar stays visible whenever content overflows.
- Playback: `QMediaPlayer` on screen.mp4, mapping output time ↔ source time through clips;
  skipping over trimmed regions; cursor + zoom overlay driven by player position.
- Keyboard: Space play/pause, ←/→ 1 frame, Shift+←/→ 1 s, S split, Delete selection,
  Backspace selected range, Ctrl+Z/Ctrl+Shift+Z, Ctrl+S save, Ctrl+E export,
  Z add zoom at playhead.
- Autosave project.json on every change (debounced 500 ms). Undo stack in C++ (command pattern
  or snapshot-based JSON diff; snapshots are fine — projects are tiny).

## 6. Code layout

```
CMakeLists.txt
src/main.cpp                 subcommand dispatch, fonts, the editor, and the no-argument open window
src/render/ FrameSource.{h,cpp} QQuickItem texture node
            VideoDecoding.{h,cpp} keeps playback off NVIDIA's VA-API driver
src/plumbing/ PlaybackDriver.{h,cpp} the editor's three QMediaPlayers
            ExportRenderer.{h,cpp} offscreen Composition.qml rendering for export
            ThemeBase.{h,cpp} theme file watcher; QtShims.{h,cpp} Qt calls the Rust side makes
crates/reel_core/src  project (JSON model, load/save, defaults, migrations), input_log
            (input.jsonl → samples/clicks/keys in video time), cursor_path, motion_track
            (spring smoothing, click ripples), zoom_timeline (auto-zoom generation, targets),
            clip_timeline (output↔source time mapping, split/trim ops), camera_timeline,
            layout_timeline, keystroke_track, easing, theme (Omarchy colors.toml),
            omarchy_paths (Omarchy state, wallpapers, recordings directory),
            shared_settings, shared_style, settings_file, compat (Qt's rules)
crates/reel_core/src/editor  the editor's document: project, history, timeline ops,
            playback decisions (crates/reel_core/src/export: plan, ffmpeg decode/encode pipes)
crates/reel_record    removed: recording belongs to the Go engine at the repository root
crates/reel_qt/src/editor.rs the `editor`/`comp` object QML uses (CXX-Qt), over
            crates/reel_qt/cpp/EditorBase.{h,cpp} (players, timers) and Exporter.{h,cpp}
            (offscreen render loop over the Rust export job)
crates/reel_qt/src/launcher.rs  the `launcher` object for the no-argument open window: it
            starts a fresh editor process on a bundle and opens the recordings folder
src/ui/     qml/Main.qml Composition.qml Timeline.qml ZoomTrack.qml ClipTrack.qml
                 SidePanel.qml *Panel.qml Welcome.qml ui/Om*.qml
            PortalFilePicker.{h,cpp} the xdg-desktop-portal file picker
plugin/     the Hyprland capture exclusion plugin
assets/     cursors/arrow.svg (cursor shapes in CursorGlyph.qml), icons (Lucide-style inline SVG), gradients.json
tests/      QtTest: test_editor, test_exporter_smoke, test_portal_file_picker (fixtures in
            tests/fixtures); the Rust crates' tests and the goldens in tests/golden run as
            ctest's rust test
pkg/        PKGBUILD, reel.desktop, reel.svg
docs/
```

## 7. Definition of done per phase

- **Phase 1 (core + recorder):** `cmake -B build -G Ninja && ninja -C build && ctest` green.
  the panel records a bundle with screen.mp4 (no cursor visible), capture.json, input.jsonl
  containing move + click samples in video px coords; `reel probe` prints counts and generated
  zoom count.
- **Phase 2 (renderer + export):** `reel export bundle -o out.mp4` renders padding,
  rounded frame, shadow, wallpaper background, smooth cursor, ripple, animated auto-zooms.
  `-o out.gif` works. Export of a 10 s 1080p60 clip finishes in < 30 s on NVENC.
- **Phase 3 (editor):** full UI above, trim/split, zoom editing, preview parity with export.
- **Phase 4 (Omarchy polish):** PKGBUILD + install script, desktop entry, notification with
  click-to-open, docs with Hyprland keybinding snippet, theme accent live-switching.

## 8. Amendments from the the reference app reverse-engineering (docs/reference-notes.md)

These override §3/§4 where they conflict. Phase 2 implements them in `core/` (with tests) and
in the renderer.

### 8.1 Motion is spring-driven and precomputed

the reference app does not tween zoom with a fixed duration/easing; every animated quantity is a
target fed to a damped spring. We do the same, and to keep preview and export identical **and**
allow random access (scrubbing), `core/MotionTrack` precomputes the whole recording once per
project change:

- Fixed integration step `1/240 s` from source time 0 to duration, semi-implicit Euler,
  state carried across steps. Output: arrays sampled at 240 Hz of
  `zoomScale, zoomCx, zoomCy, cursorX, cursorY, cursorScale, cursorOpacity, cursorRotation`.
- `MotionTrack::sample(t)` linearly interpolates between the two nearest steps.
- Recompute is cheap (a 10 min recording = 144k steps); run it on a worker thread, debounced,
  and swap atomically. The exporter always waits for a fresh track.

Spring parameters (per-project, editable in the Zoom/Cursor panels, defaults from the reference app):

```
screenMovementSpring   { mass: 2.25, stiffness: 200, damping: 40 }   // zoom scale + center
mouseMovementSpring    { mass: 3,    stiffness: 470, damping: 70 }   // cursor position
mouseClickSpring       { mass: 0.3,  stiffness: 300, damping: 30 }   // cursor scale on click
```

Spring form: `a = (stiffness * (target - x) - damping * v) / mass`.

`project.zoomStyle` becomes:

```jsonc
"zoomStyle": {"spring":{"mass":2.25,"stiffness":200,"damping":40},
              "snapToEdgesRatio":0.25,      // legacy field, ignored; see 8.3
              "instantAnimation":false}
"cursor": { ..., "smoothing": true,  // uses mouseMovementSpring; false = raw
            "spring":{"mass":3,"stiffness":470,"damping":70},
            "clickShrink":0.8, "rotateOnXMovementRatio":0.5 }
```

Drop `transitionIn/transitionOut/easing/followSmoothing/followDeadZone/lookahead`. Keep
`Easing.h` only for UI/ripple animations.

### 8.2 Auto-zoom generation (replaces §3 rules)

For every button-down at video time `t` (seconds):

```
start = max(t - 0.3, 0)
end   = min(t + 2.5, duration - 0.8)
```

- Ignore clicks at or after `duration - 1.0`.
- Union overlapping ranges; merge ranges whose gap is ≤ 2.5 s.
- Level 2.0, target auto. Min editable zoom length 1.0 s; splits leave ≥ 0.1 s each side.
- Zoom level range is continuous 1.0 … 4.0 (slider), step 0.2 via keyboard.

### 8.3 Zoom target evaluation (replaces "dead-zone follow" in §3)

Zoom target for a range at time `t`, in normalized cropped-source coordinates:

- **manual**: `manualTargetPoint`.
- **auto**: the latest cursor sample at or before `t` (if none, the nearest sample before or
  after the range start). The camera follows the pointer directly, as the live manual camera
  does, so the click stays under the pointer.
- Both clamp the center so the viewport stays inside the frame; auto zoom no longer applies
  an edge-snap bias. `snapToEdgesRatio` stays in the file for older projects but is ignored.
- Outside any range the target is scale 1, center (0.5, 0.5).
- The spring (8.1) chases the zoom scale; the centre is the pointer sample directly, so it
  never lags the click. `instantAnimation` snaps within 0.1 s of a range boundary.

### 8.4 Cursor details

- Load-time decimation of raw samples: keep the first; drop a sample if it is within one frame
  window (`1/fps`) of the last kept one or moved < 1 px.
- Rotation: `clamp((x(t) - x(t - 0.4)) * 0.03 * rotateOnXMovementRatio, -20, 20)` degrees.
- Click: cursor scale target `0.8` from up to 130 ms **before** a button-down (we know the
  future) until button-up, via `mouseClickSpring`.
- Click ring: the Cursor panel's **Effect** is None or Circle; `circle` and the
  default `ripple` both render the reference app's default ring of radius
  `16 * cursorSize` px @1080p, line width 2, alpha 0.6, lifetime 450 ms; scale
  `0.2 → 3.5` and alpha knots `[0, .05, .8, 1] → [0, 1, 0, 0]` over the first 150 ms … 450 ms.
  Ring color: black at 0.6 alpha (the reference app) — we use the Omarchy accent by default with a
  "ring color" option.
- `hideWhenIdleMs`: hidden style `{alpha 0, scale 0.8}`, pre-reveal 250 ms before the next move.

### 8.5 Frame/shape defaults

```
frame.padding 0.10 (ratio of the shorter output side), radius 12 @1080p,
shadow { enabled: true, intensity 0.25, blur 40, distance 10, angle 90 }
border { enabled:false, width 7, color "#000000", alpha 1.0 } // outside the video edge
cursor.size 1.5
background default: type "none", wallpaper "omarchy:current"
```

### 8.6 Aspect presets and export

Aspect: Auto (null), Wide 16:9, Square 1:1, Classic 4:3, Vertical 9:16, Tall 3:4, Portrait 4:5.

Export:

```
MP4: height Native | 720 | 1080 | 1440 | 2160, fps 120/60/50/30/25/24/20/10,
     quality studio|social|web (web-high and web-low still read from old projects)
     bitrate = floor(w*h*fps*m), m: web-low .0075, web .0175, social .05, studio .3
     h264_nvenc -b:v <bitrate> -maxrate <bitrate*1.2> -bufsize <bitrate*2> -profile high, then
     h264_vaapi -rc_mode VBR (same rates, non-NVIDIA render node), fallback libx264; RGB converted
     with BT.709 limited range and tagged bt709/bt709/bt709/tv
GIF: height 480 | 720 | 1080, fps 50/30/25/20/15/10, quality studio (palettegen/paletteuse) |
     social (plain gif encoder), loop on/off, then gifsicle --optimize=3 --lossy=30 if installed.
Defaults: MP4 starts from the take's frozen preset (source fps, Native/source height, the panel's
export quality; a take without one uses 60/social/1080)  GIF { fps 15, quality studio, height 480 }
```

Clip speed choices: 0.5 0.75 1 1.2 1.4 1.6 1.8 2 3 4 8 16 24 (stored as `speed`).

## 9. Clip layouts

These extend §3 and §4.

### 9.1 Model

```jsonc
"clips": [
  {"id":"intro","in":0.0,"out":8.2,"speed":1.0,"layout":"camera"},   // webcam full frame
  {"id":"c1","in":8.2,"out":95.0,"speed":1.0},                        // "default": screen + bubble
  {"id":"c2","in":95.0,"out":110.0,"speed":1.0,"layout":"screen"}     // screen, no bubble
],
"camera": { ..., "fullFrame": "fill" }   // fill | square
```

`layout` is written only when it is not `default`, so projects without layouts are unchanged.
Splitting a clip copies its layout to both halves.

### 9.2 Evaluation (`core/LayoutTimeline`, pure, unit-tested)

`sampleLayout(clips, outputTime, cameraAvailable, bubbleEnabled)` returns `cameraFull` (0 bubble,
1 full frame) and `bubble` (bubble visibility). Targets: `camera` → {1, 0}; `screen` → {0, 0};
`default` → {0, camera.enabled}; without a camera every layout is {0, 0}. Clip `k` eases from
clip `k - 1`'s target to its own over its first `min(0.5 s, clip output length)` with
easeInOutCubic, so every clip ends on its target. Layouts use output time, so transitions are
the same across cuts and speed changes.

### 9.3 Rendering

`CameraOverlay` interpolates position, size and corner radius from the bubble rect to the full
rect by `cameraFull`; border and shadow fade with it. The full rect is the canvas (`fill`) or the
largest centred square (`square`); `square` adds a blurred copy of the camera behind it
(`BlurredBackdrop`, a 24 px capture blurred and scaled to cover; a dark fill under software
rendering). The camera is cover-cropped to its current rect. Opacity is `min(1, cameraFull +
bubble)`, so no layout change dips the camera. Once `cameraFull` reaches 1 the background, stage
and keystrokes are not drawn. A camera layout shows the camera's first frame before the camera
started. Export decodes the camera whenever a clip uses the camera layout, at a size that covers
the output.

Preview: the camera player is re-seeked when it drifts more than 250 ms from the screen, or more
than 80 ms while a camera layout is on screen.

### 9.4 Inserted videos

```jsonc
{"id":"m-…","in":0.0,"out":14.2,"speed":1.0,"media":"media/demo.mp4","fit":"fit"}  // fit | fill | framed
```

`media` is bundle-relative and must stay inside `media/` (`sanitizedMediaPath`); a clip whose
path escapes it is dropped on load. Clips without `media` are pieces of the recording, which stay
in recording order: a recording clip's in/out move between the nearest recording clips
(`ClipTimeline::recordingBounds`), an inserted clip's within its video. At least one recording
clip always remains. Zooms, the motion track, keystrokes and the camera use recording time
(`ClipTimeline::recordingSourceTime`, which inside an inserted clip is the recording time it
interrupts), and `outputRange` never maps recording time into an inserted clip.

Inserting probes the file (`media_probe` in reel_core: display size after rotation and sample aspect,
video-stream duration), reflinks it (`FICLONE`) or copies it to `media/.name.part`, renames it
to a unique name, then splits the clip at the playhead and inserts the new clip under one undo
snapshot. Undo never deletes media files.

Rendering: `MediaLayer` draws the inserted clip with its own `RoundedFrame` (FrameSource
`mediaFrameSource`, framed only for `framed`) and, for `fit`, a `BlurredBackdrop`. While it is
on screen the stage, camera and keystrokes are hidden; for `fit` and `fill` the background too.
Export decodes each clip from its own file, scaled to cover the output. Audio is one segment
per clip in output order: the recording (gated by the desktop/mic toggles), the inserted file
opened at its in point (`-ss in -t length -i`), or `anullsrc` silence; each is resampled to
48 kHz stereo, tempo-adjusted, padded and trimmed to the clip's exact output length, then
concatenated. Click sounds skip inserted clips. A missing inserted file fails the export.

Preview: a second `QMediaPlayer` plays inserted clips. `playing` is the transport's state, not a
player's, so handing playback from one player to the other (the incoming one starts before the
outgoing one pauses) does not toggle it. While a recording clip is active the inserted clip after
it is loaded and paused on its first frame, and during an inserted clip the screen player waits
where the recording resumes. A player's end of media also ends its clip. The media layer stays
hidden until the loaded file has delivered a frame.

