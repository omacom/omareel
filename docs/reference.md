# Reel reference

Detailed reference for the Reel CLI, settings, runtime files, troubleshooting,
and uninstall. See the [README](../README.md) for installation and panel usage.
A normal install is `omarchy plugin add`. Run `install.sh` afterward to install
the editor package if missing and add the optional Hyprland keybindings.

## CLI

The panel is a front end for the `reel` command. The command is also usable on
its own:

| Command | Action |
| --- | --- |
| `reel` | Show the current state (same as `reel status`) |
| `reel start [options]` | Pick a target and start recording |
| `reel edit [bundle]` | Open a `.reel` bundle in the editor, or the empty editor window without a bundle |
| `reel play <take>` | Play the take's rendered export, or its raw capture when it has not been exported |
| `reel toggle [options]` | Start a take, or stop the active one |
| `reel stop [--discard]` | Stop and save, or stop and discard |
| `reel pause` | Pause the active take |
| `reel resume` | Resume a paused take |
| `reel toggle-pause` | Pause or resume |
| `reel status [--json]` | Print the current state |
| `reel replay [status] [--json]` | Print the replay buffer state |
| `reel replay start [--target focused\|monitor:NAME] [--seconds N] [--fps 0\|30\|60\|120] [--storage ram\|disk]` | Arm the rolling buffer, restarting it when its options changed. `--fps 0` is the default and follows the recording frame rate |
| `reel replay stop` | Stop the buffer without saving it |
| `reel replay save` | Save the whole buffer as a take |
| `reel replay ensure` | Arm the buffer when `replayBuffer` is on |
| `reel recent [--json] [--limit N]` | List recent takes (bundles carry their rendered outputs in `renders`); the default limit is 8 |
| `reel audio-devices [--json]` | List audio capture devices available to the active recorder |
| `reel trash <file>` | Move a take to the trash |
| `reel thumbnails [--limit N]` | Generate missing thumbnails for recent takes |
| `reel rename <file> <name>` | Rename a take, keeping its preview and sidecars |
| `reel config <command>` | Read or write settings |
| `reel preview [--json] [--note-only]` | Capture a still of the focused monitor |
| `reel export <bundle> -o <file.mp4\|file.gif> [options]` | Export a recording bundle with the Reel editor |
| `reel probe <bundle>` | Print a JSON summary of a bundle |
| `reel webcams [--json]` | List the cameras available for the webcam corner |
| `reel output` | Print the folder finished videos are written to |
| `reel doctor` | Check tools and print diagnostics |

`reel record` is an alias for `reel start`, kept for older keybinds and
scripts. The editor no longer starts a recorder; recording is the panel's Go
engine. The alias accepts the hidden `--stop`, `--cancel`, `--fullscreen`,
`--with-desktop-audio`, `--with-microphone-audio`, and `--no-open` flags, so
scripts and keybinds written against `reel record` keep working.

A finished take does not own the engine while it is saved. `reel stop` hands
the take to its own save job and returns, so `reel start` and `reel toggle` can
begin the next take immediately; any number of save jobs can run beside the
recorder. `reel status --json` lists live jobs under `saves`, and `reel status`
reports `Saving` while at least one job is still running. A crashed save job is
released by the usual reconcile, so the panel never keeps a stale saving row.

### Replay buffer

`reel replay start` arms one long-lived `gpu-screen-recorder` in replay mode on
the focused monitor. It keeps the configured window in RAM (or on disk) and
writes nothing until `reel replay save` asks it for the whole buffer. The saved
clip moves through the ordinary save pass: a hidden capture name, preview,
a history entry, and the saved-toast. `reel replay save` returns
the final path before the save pass finishes, like `reel stop`.

The buffer runs beside a normal take; starting a take does not stop it. Length
is `replayLength` (15, 30, 60, 120, 300, or `custom`) and a custom value in
`replaySeconds`; both are clamped to 2–3600 seconds. `replayFps` is the buffer's
frame rate: `0` (default) follows the recording frame rate, and `30`, `60`, or
`120` pin it. An unsupported value is reported instead of being rewritten. Takes
keep their own frame rate. `replayStorage`
is `ram` (default) or `disk`. Changing a capture option—frame rate, quality, codec,
resolution, or audio—restarts the buffer on the next
`reel replay start`. Saved clip lengths are approximate: the encoder keeps whole
GOPs, so a "30s" buffer can save a second or two beyond 30s.

Replay is GPU-only. `gpu-screen-recorder` is required; the `wf-recorder` CPU
fallback has no rolling buffer. Replay clips are plain captures: click zooms,
the click ring, and the webcam corner are not built into a rolling buffer,
because those are save-pass features that need per-take telemetry. The focused
monitor is resolved when the buffer starts; switching monitors does not follow.
Saved replays have no pointer log, so their `screen.mp4` keeps the compositor
pointer and the editor does not draw its synthetic cursor over them.

`reel replay ensure` is the login path: it arms the buffer when
`replayBuffer` is on. The shell service runs it once after setup. The panel's
**Replay buffer** switch writes `replayBuffer` and calls start/stop directly, so
the stored intent is what the next login uses.

`reel toggle` accepts the same options as `reel start`. `reel stop` fails when
no take is active. `reel trash` accepts only files inside the recordings folder.
`reel rename` keeps the recording extension, refuses names that already exist or
belong to another folder, and moves the preview, telemetry, project, zoom, and
rendered files with the take. Only finished takes can be renamed. Names ending
in `-untrimmed` or containing `.capture` or `.part.` are reserved.

### Start options

| Option | Values | Default |
| --- | --- | --- |
| `--target` | `focused`, `portal`, `monitor:NAME`, or `region:WxH+X+Y` | picker |
| `--desktop-audio` | `on`, `off` | `off` |
| `--microphone-audio` | `on`, `off` | `off` |
| `--desktop-device` | audio device ID from `reel audio-devices --json` | empty (`default_output`) |
| `--microphone-device` | audio device ID from `reel audio-devices --json` | empty (`default_input`) |
| `--webcam` | `off`, `small`, `medium`, `large` | `off` |
| `--webcam-device` | camera path, such as `/dev/video0` | first camera |
| `--countdown` | seconds, clamped to 0–60 | `0` |
| `--fps` | `30`, `60`, `120` | `60` |
| `--quality` | `very_low`, `low`, `medium`, `high`, `very_high`, `ultra` | `very_high` |
| `--codec` | `auto`, `h264`, `hevc`, `av1` | `auto` |
| `--resolution` | `0x0`, `3840x2160`, `2560x1440`, `1920x1080`, `1280x720` | `1920x1080` |
| `--output-dir` | folder path; `~` expands | XDG Videos `/reel` |
| `--filename-prefix` | text prepended to the timestamp | empty (`reel-`) |
| `--manual-zoom` | `on`, `off` | `on` |

Normal takes are cursor-free; there is no pointer-capture option. The pointer is the editor's
synthetic overlay. When a client hides its pointer during the take, such as in a fullscreen
game, or `cursor:invisible` hides it, the recorder writes that visibility into the bundle and the
editor hides the synthetic pointer for the same intervals. Hyprland's own
`cursor:hide_on_key_press` and `cursor:inactive_timeout` do not hide the synthetic pointer; idle
hiding comes only from the editor's **Hide when idle** setting, which is off by default. A bundle
with no pointer events at all—a saved replay, or a take whose input devices could not be
read—gets no synthetic pointer, so an empty input log cannot show a stationary cursor at the
centre. Takes recorded before visibility events carried a version keep the synthetic pointer
visible through their legacy `v` events, since those also followed Hyprland's own hide
conditions.

Stop an active take before installing or updating. The plugin reload removes the
shell process that keeps the recorder's telemetry listener alive, so the take
would keep recording without pointer data and editor click zooms would stop for
the rest of it. The installer refuses while Reel is recording or saving.

The default caps the capture at 1080p; `0x0` keeps the selected crop or monitor at native size.
`--microphone-audio` also has the alias `--mic`.
`reel preview --note-only` resolves the monitor and note without writing a still.

`--target` skips the picker. `--target focused` records the monitor Hyprland
has focused, which is what the panel's `Shift+R` shortcut sends. Without a
target, Reel opens the picker, and an output that
`gpu-screen-recorder --list-capture-options` does not list as a KMS monitor
falls back to `portal`: the system dialog chooses the source, and an area take
records the whole output. This is the path for a headless Hyprland output
created with `hyprctl output create headless`. `--target portal` selects it
explicitly, which is also useful in scripts. When Hyprland has a focused
monitor, `--target portal` saves the chosen source under that monitor's token
so later monitor takes can use manual zoom.

Examples:

```sh
reel start --countdown 3
reel start --microphone-audio on
reel start --target focused
reel start --target portal
reel toggle-pause
reel stop
```

## Capture backends

Reel records with `gpu-screen-recorder` when it is installed. If it is missing,
or it exits before producing a frame — a GPU the recorder does not support, for
example — Reel falls back to `wf-recorder` and encodes on the CPU, the same
order Omarchy's own recorder uses. The take then goes through the same save
pass as a GPU take.

The CPU fallback has a narrower capture surface:

- `--target portal` is GPU-only. Monitor and area takes work.
- Audio is one stream. With desktop and microphone both on, Reel mixes them
  through a temporary null sink so the take still carries both; the sink is
  unloaded when the take stops.
- `--resolution` is GPU-only. The fallback records at native size.
- Pause, resume, and the recorder IPC socket are unavailable. The panel labels
  the control **No pause** for that take, and `reel pause` says so.
- **Manual zoom** is disabled for a CPU-fallback take. Live manual zoom needs
  the GPU recorder's portal capture path, so Reel turns it off and records at
  1× rather than skipping the only usable backend. Without the plugin the
  fallback hides the compositor pointer for the take so `screen.mp4` stays
  cursor-free; the editor draws the synthetic pointer instead.
- Quality presets map to libx264, libx265, or libsvtav1 with a CRF; expect a
  larger file than a hardware take at the same preset.

On AMD Polaris GPUs, even a `gpu-screen-recorder` take is encoded on the CPU:
that generation's VCE ring can hang mid-recording and take the compositor's
VRAM with it, so Reel avoids starting hardware encoding there.

`reel doctor` reports which recorder Reel will use. The take's log line starts
with `capture: backend=...`.

## Settings

Settings live in `~/.config/omarchy/reel.json`. The panel writes its capture
settings there before the next take, so a change made in the panel is what
`reel start` uses. The editor reads and writes the shared cursor, keystroke,
and output keys; the rest of the recording settings belong to the panel's Go
recorder. Unset keys fall back to the panel defaults above.

| Key | Panel row | Editor control |
| --- | --- | --- |
| `fps` | — | Export → Frame rate |
| `quality` | — | — |
| `exportQuality` | — | Export → Quality |
| `resolution` | — | Export → Resolution |
| `openEditor` | Recording → Open editor after saving | — |
| `cursor` | — | Cursor → Show cursor |

`fps` and `resolution` are capture settings and have no panel row. Fresh
installs default to 60 fps and a 1080p cap (`resolution`: `1920x1080`); change
raw capture with `reel config set fps 120` or
`reel config set resolution 0x0` (Native). A stored `fps` or `resolution` is
kept, including `0x0` (Native) and 120 fps; an older file still on the previous
untouched `0x0` default moves to 1080p once. The replay buffer follows the same
capture frame rate and resolution cap.

The recorder freezes `fps`, `quality`, `resolution`, and `exportQuality` into
the take's `capture.json` (and into the recorder-written `project.json` for a
manual-zoom take). The editor starts a new project from those values. Changing
the export frame rate or size stays in that take's `project.json`; only the
export quality preset (`exportQuality`) is written back to `reel.json`, so a
small share export never lowers what the next take captures. The export dialog
offers the full standard sizes and frame rates, including upscaling when chosen.

The old `~/.config/reel/settings.json`, `~/.config/omareel/settings.json`, and
`~/.config/omarecord/settings.json` are migration sources only. The old panel
widget's `outputDir` and `exportQuality` in Omarchy's `shell.json` are imported
into `reel.json` once; later clears in `reel.json` stay cleared. The recorder
fills capture settings from the omareel/omarecord files while `reel.json` lacks
them, and the editor reads `outputDir` from them when `reel.json` has no value;
new saves write `reel.json` alone. The old `~/Videos/omareel` and
`~/Videos/omarecord` recording folders are merged into `~/Videos/reel` on first
use, leaving conflicting files in the old folder. The old
`omareel-capture-exclude` Hyprland plugin is unloaded before the Reel capture
plugin loads.

The retired `omareel`, `omarecord`, and `reel-editor` command names are not
installed. Use `reel` for recording and the CLI and `reel edit` for the editor. Presets under `~/.config/omareel/presets` stay listable and loadable in
the editor and are deleted from both locations when removed.

| Command | Action |
| --- | --- |
| `reel config path` | Print the settings file path |
| `reel config show` | Print the stored settings merged over the defaults |
| `reel config init` | Write default settings if the file does not exist |
| `reel config set <key> <value>` | Set one key; the value is parsed as JSON when possible |
| `reel config apply [json]` | Merge a JSON object into the settings |

```sh
reel config path
reel config set filenamePrefix Demo
reel config apply '{"fps": 60}'
```

Scalar values written as text are accepted, so an older or hand-edited file
with `"fps": "30"` or `"cursor": "off"` keeps working. Unknown keys are
preserved through every read and write.

If the JSON argument to `config apply` is omitted, Reel reads it from stdin.

The panel's filename-prefix and rename fields accept typing and bounded paste
only. Every standard paste binding, including the dedicated Paste key, is
intercepted before Qt's native handling. Paste runs `bin/clipboard`, which
stops at 4096 bytes with a hard deadline; the field then refuses line breaks,
control characters, and text over 200 characters. Qt's native paste is
intercepted so an oversized or streaming clipboard never enters the shell
process.

`webcamDevice` is empty by default, which records the first camera Reel finds.
Settings -> **Input devices** -> **Camera** lists the first available camera
plus the cameras from `reel webcams` and stores the camera's `/dev/v4l/by-id`
link, which stays the same when cameras are unplugged or plugged in a different
order (a `/dev/videoN` node is stored only when udev made no link). The list is
read when the panel opens, when settings open, and whenever the Devices page
opens, so a camera plugged in while the shell runs appears without a reload. A
chosen camera that is unplugged stays selected and shows as unplugged; a take
started while it is missing uses the first camera found and says so in a
notification. The device only matters while **Webcam corner** is on.

`replayBuffer` is off by default and appears in Settings → **Recording** as
**Replay buffer**. **Buffer length** stores `replayLength` (15, 30, 60, 120,
300, or `custom`) and, for a custom length, `replaySeconds`; a custom value is
clamped to 2–3600 seconds. The advanced **Buffer frame rate** (`replayFps`:
`0` follows the recording frame rate, `30`, `60`, or `120` pin it) and
**Buffer storage** (`replayStorage`: `ram` or `disk`) are configured with
`reel config`, not shown in the panel. When the buffer is on, the shell service
arms it after login, and the panel's switch arms or stops it immediately. The
other capture settings—frame rate, quality, codec, resolution, cursor, and
audio—are shared with normal takes. The buffer encodes in CBR so its memory use
stays predictable; the quality preset maps to 4–30 Mbps, deliberately lighter
than a take's QP encode because the buffer runs continuously.

The pointer's visibility is the editor's **Cursor → Show cursor** switch
(`cursor`). The panel has no cursor row: every take is captured without a
pointer, and the editor draws the synthetic pointer unless that switch is off.
The editor writes `reel.json`, and a panel-started take uses that value. The
synthetic pointer is also hidden over any stretch where a client or
`cursor:invisible` hid the pointer (for example in a game), and for a bundle
with no pointer events at all.
`reel config set cursor on` sets the shared default from the CLI. Reel records
local pointer movement and clicks for the editor's cursor, click ring, and
click zooms; that needs read access to `/dev/input`. Add your user to the `input` group
(`sudo usermod -aG input "$USER"`) and log in again. If the devices cannot be
read, the take still records and simply has no pointer telemetry, so the editor
does not draw a synthetic pointer for it.

The editor owns the pointer's appearance, clicks, and keystrokes. They live in
its **Cursor** and **Keystrokes** panels. Shared cursor and panel defaults are
stored in `reel.json`, but a new saved take starts raw: it keeps the capture,
editable manual zooms, and synthetic cursor, while click ring, click sound,
keystrokes, background, and camera bubble start neutral. Those effects are added
per take in the editor and are not rendered from the last take's choices.

| Key | Editor control | Meaning |
| --- | --- | --- |
| `cursor` | Cursor → Show cursor | Draw the pointer over the take |
| `cursorSize` | Cursor → Size | Synthetic pointer scale, 0.5–3× |
| `cursorStyle` | Cursor → Style | `kite`, `arcade`, `adwaita` (`dark-arrow` is the older name), `light-arrow`, `dot`, or `hand`; Kite and Arcade follow the active Omarchy theme colors |
| `cursorSmoothing` | Cursor → Motion | Spring-smooth the pointer; the motion presets also set `cursorSpringMass`, `cursorSpringStiffness`, and `cursorSpringDamping` |
| `cursorClickShrink` | Cursor → Advanced → Click shrink | How far the pointer shrinks on a click, 0–2× |
| `cursorClickSound` | Cursor → Sound | `none` or `soft` |
| `cursorRingColor` | Cursor → Ring color | The editor's click ring colour |
| `cursorHideIdleMs` | Cursor → Hide when idle | Milliseconds, or `-1` never (default); only this setting hides the working pointer while idle |
| `keystrokesEnabled` | Keystrokes → Show keystrokes | Show bound Omarchy shortcuts over the video in the editor |
| `keystrokesPosition` | Keystrokes → Position | A corner or edge of the frame |
| `keystrokesSize` | Keystrokes → Size | Pill scale, 0.5–2× |
| `keystrokesHoldMs` | Keystrokes → Hold | How long a pill stays up, in milliseconds |
| `cursorRotateOnXMovementRatio` | Cursor → Advanced → Movement rotation | How much horizontal movement rotates the pointer, 0–2× |

The pointer's appearance, click, and keystroke rows live only in the editor. The
panel's **Recording → Effects** section keeps **Manual zoom**; the editor's **Cursor** panel owns **Show cursor** and the **Effect**
choice (`None` or `Circle`), click sound, and ring colour in `project.json`, and
its **Keystrokes** panel owns the shortcut pills, including the show switch,
position, size, hold, and the raw spring keys (or `reel config set`). A new
saved take records `raw` in `capture.json` and starts without a click ring,
click sound, keystroke pills, background, or camera bubble; add them in the
editor, where they are saved to that bundle's `project.json`. Older bundles
without the raw flag still start from the shared cursor and keystroke values
in `reel.json`, with the click ring **Circle** by default.

All capture keys are Go-recorder settings: desktop audio, microphone, webcam,
countdown, frame rate, quality, codec, resolution, replay, recordings folder,
filename prefix, and whether the editor opens after a save. Frame rate,
quality, codec, and resolution are not panel rows: they stay at 60 fps, Very
high, Auto, and a 1080p cap by default and are changed with `reel config set
fps`, `reel config set quality`, `reel config set codec`, and `reel config set
resolution`.
The recorder also freezes the take's **export quality** into `capture.json`, and
the editor starts its export dialog from it. Changing the dialog's frame rate or
size stays in that take's `project.json`; only the export quality writes
`exportQuality` back to `reel.json` for the next take.

## Click zooms

Click zooms belong to the editor's **Zoom** panel. **Regenerate zooms** builds
short zoom blocks from the clicks recorded in `input.jsonl`; the panel has no
auto-zoom row and the recorder never bakes click zooms into `screen.mp4`. A
touchpad tap counts too when the compositor has tap-to-click on; a physical
click always counts. The magnification is 2×. The editor keeps its old `auto_zoom`
handling for older bundles: a bundle with `auto_zoom: true`, or without the key,
still generates click zooms on first open; new bundles record `auto_zoom: false`
and start without click zooms. The removed panel keys `zoomOnClicks`,
`autoZoom`, and `autoZoomDepth` are ignored and preserved in old config files.

The editor builds click zooms from the take's `input.jsonl` using the
recorder's timed blocks, not from the live zoom:

- A press starts a block. Every left or right button down inside the capture is
  a zoom anchor; left, right, and middle presses in the editor's manual zoom
  edits keep their own behavior.
- A click outside the recorded monitor, window, or area is ignored completely.
  Clicks exactly on the right or bottom edge are outside the half-open frame.
- Presses join one cluster when they are within 2.5 s of the previous press and
  350 px of the cluster centre. Each cluster becomes a block that starts
  zooming in 0.6 s before its first press, reaches the depth on the press, holds
  until 0.9 s after its last press, then eases back out over 1.2 s.
- Clusters less than a second apart stay in one zoomed group and pan between
  their click targets; separate groups zoom out and in again.
- The generated blocks carry sparse camera keyframes with the recorder's spring
  easing, so preview and export play the timed in/out curve exactly. Editing a
  block's level or target clears those keyframes and uses the edited value.
- The viewport is clamped inside the capture at every depth.
- Pointer sync samples hold the synthetic cursor still through idle gaps; the
  cursor does not creep toward the next click while the mouse is stopped.
- Manual keyframe times are saved-take time: the countdown is subtracted, so a
  zoom stays on its click after trimming.

Every take collects pointer telemetry for the editor. If the telemetry is
missing or unreadable the take saves normally; the editor opens it without
click zooms.

A new bundle has no `project.json`; the editor creates one on first open with
the take's frozen output preset applied. Click zooms are added with the editor's
**Regenerate zooms** button. A bundle recorded with manual zoom gets
its `project.json` from the recorder, with the live intervals as editable
manual zooms; clicking **Regenerate zooms** replaces those, and existing
automatic zooms, with click zooms. Older bundles may mark those intervals
`baked` because their `screen.mp4` already contains the zoom; the editor shows
them, does not apply them, and leaves them out of regeneration. The bundle is owner-only and its files are removed when the take is
trashed. Edit a bundle in the Reel editor. The older hidden `.reel/` sidecar
and old MP4 takes saved before bundles remain listed and playable but are no longer re-rendered by the recorder.

## Click ring

The click ring belongs to the editor's **Cursor** panel. Its **Effect** choice
is stored per bundle in `project.json` as `cursor.clickEffect`: **None**
(`none`) or **Circle** (`circle`, with the default `ripple` read as Circle).
The editor builds the ring from the bundle's `input.jsonl` pointer events and
renders it into previews and exports; the recorder does not draw it into
`screen.mp4`.

- **Circle** is Omareel's click ring: a theme-accent expanding ring with a dark
  hairline at each recorded click, following the cursor and zoom camera.
- **None** turns the ring off. New saved takes start with **None**; older
  projects without the raw flag default to **Circle**.

The effect color comes from the active Omarchy theme's `accent`, read from
`~/.local/state/omarchy/current/theme/colors.toml` (or the older
`~/.config/omarchy/current/theme/colors.toml`). The Cursor panel's ring colour
overrides it. A take without readable `/dev/input` still saves, just without clicks.

When **Manual zoom** magnifies a take, the live display zooms but `screen.mp4`
stays at 1×. Reel mirrors the live zoom factor into the runtime folder so
telemetry can stamp each press, records the intervals as editable manual zooms,
and the editor applies them while drawing the synthetic cursor for the whole
take. The rigid camera pins the point under the pointer to the crop centre
(clamped at the monitor edges), so the recorded points and click ring stay on
the content that was under the pointer. Older baked takes already contain the zoom
in `screen.mp4`; the editor shows those intervals but does not apply them again.

Telemetry starts at encoder launch, but the video starts at its first captured
frame. A cold encoder can take seconds to produce that frame, so the first
frame's timestamp is written into the telemetry and the reader subtracts the
gap. A click is therefore placed on the frame it happened on, not several
seconds later on different content.

## Shortcut pills

Shortcut pills belong to the editor's **Keystrokes** panel, which has the
**Show keystrokes** switch plus position, size, and hold. The panel has no
separate live toast style: shortcut keys are recorded into the bundle's
keyboard log, and the editor draws the same pills in the preview and finished
video when the switch is on. Only the shortcuts bound in Hyprland/Omarchy are
recorded; application shortcuts, passive hooks, and text typing never enter the
log. Keycode binds (`code:N`) are matched by physical key and labelled with the
symbol the active layout prints on it, so `SUPER + ^` shows for the `code:21`
bind on JIS and `CTRL ALT + ^` for the Reel zoom bind on German.
`reel config set keystrokesEnabled on` sets the editor's switch from the CLI.

## Share exports

A `.reel` bundle exports in the editor (`Ctrl+E`) or from the CLI through the
same exporter:

```sh
reel export ~/Videos/reel/MyTake.reel -o ~/Videos/reel/MyTake.mp4
reel export ~/Videos/reel/MyTake.reel -o ~/Videos/reel/MyTake.gif --gif-fps 15
```

`-o` is required and must end in `.mp4` or `.gif`. Common options are `--fps N`,
`--width W`, and `--quality low|medium|high|best|web-low|web-high|social|studio`.
GIF-specific overrides are `--gif-fps N` and `--gif-width W`; `--timing` prints
decoder/encoder timing. `reel export` requires the editor package, forwards to
the editor package's internal exporter, prints the output path on stdout, and
preserves the editor's exit status. The original take is never replaced.

The editor dialog offers the same settings plus aspect presets on the active
Omarchy theme's canvas (padding, rounded corners, and shadow). See
[`editor/docs/USAGE.md`](../editor/docs/USAGE.md) for the editor's export options
and environment variables.

## Default render

Every take records the untouched 1× capture and saves the editable `.reel`
bundle. Saving does not render a video. Open the take in the editor and export
when you want an MP4. New editor projects start with no background, so that
export is the capture with the synthetic cursor and any live manual zooms — no
theme canvas, padding, frame, shadow, camera bubble, click zooms, click ring,
or keystroke pills. Add those in the editor when you want them;
the bundle keeps
pointer/click and keyboard telemetry, audio, and the optional `camera.mp4` track
beside the cursor-free `screen.mp4`, and every editor panel can change the look
and export again.

## Save pass

A take is written by the encoder to a hidden capture name inside its bundle,
then finished: the countdown is trimmed, the audio is normalized, and the bundle
publishes `screen.mp4`, `capture.json`, `input.jsonl`, the camera track, and the
thumbnail.
`capture.json` also freezes the capture frame rate, the resolution cap, the
capture level, and the export preset the take was recorded with, so the editor
starts from them later.
The bundle appears in history only when that pass succeeds. The editor owns the
camera path, cursor, click ring, framing, and export; the save pass does not
render them and never replaces `screen.mp4`.


## Runtime files

| Path | Contents |
| --- | --- |
| `~/.config/omarchy/reel.json` | Settings shared by the panel, the CLI, and the editor |
| `~/.config/reel/settings.json` | Legacy settings source; read once for `outputDir` migration |
| `$XDG_RUNTIME_DIR/reel/state.json` | Live state the bar watches |
| `$XDG_RUNTIME_DIR/reel/replay.json` | Replay buffer state: length, storage, resolved frame rate, and target |
| `$XDG_RUNTIME_DIR/reel/replay.sock` | Save IPC to the buffer's `gpu-screen-recorder` |
| `$XDG_RUNTIME_DIR/reel/replay.pid` | Live replay encoder pid |
| `$XDG_RUNTIME_DIR/reel/saves` | One small record per running save pass |
| `$XDG_RUNTIME_DIR/reel/last.json` | Metadata for the last completed take |
| `$XDG_RUNTIME_DIR/reel/reel.log` | Recorder and save-pass log; kept across takes and rotated to `reel.log.1` at 4 MB |
| `$XDG_RUNTIME_DIR/reel/recorder.sock` | Pause/resume IPC to `gpu-screen-recorder` |
| `$XDG_RUNTIME_DIR/reel/pa.modules` | Temporary PulseAudio modules for the CPU fallback's combined audio |
| `$XDG_RUNTIME_DIR/reel/session.telemetry.jsonl` | Pointer telemetry for the active bundle |
| `$XDG_RUNTIME_DIR/reel/session.keys.jsonl` | Shortcut-only keyboard log for the active bundle |
| `$XDG_RUNTIME_DIR/reel/session.zoom.jsonl` | Live manual-zoom samples for the active bundle |
| `$XDG_STATE_HOME/omarchy/reel/portal-<monitor>.token` | Portal output-selection token for that monitor's manual-zoom takes (`portal.token` is used by `--target portal`) |
| `$XDG_RUNTIME_DIR/reel/camera.pid` | Camera track encoder pid while a bundle records |
| `$XDG_RUNTIME_DIR/reel/webcam-preview.json` | Live webcam preview stream URL (with its per-preview access token), placement, and bubble style while a webcam take records |
| `$XDG_RUNTIME_DIR/reel/zoom-factor` | Live manual zoom factor mirrored for telemetry |
| `$XDG_RUNTIME_DIR/reel/next-preview-*.jpg` | Still produced by `reel preview` |
| `~/.reel/previews` | History and notification thumbnails; survives cache cleanup |
| `~/.local/state/omarchy/reel/pending-quarantine.json` | Captures withheld from history until their countdown is moved aside |
| `~/Videos/reel` | Default recordings folder (`outputDir`): takes as `<take>.reel/` bundles with `screen.mp4`, `screen.mp4.ts`, `capture.json`, `input.jsonl`, `thumb.jpg`, optional `camera.mp4`, a recorder-written `project.json` for a manual-zoom take, and `render.json` when a rendered video was recorded for the bundle, plus rendered videos and exports |
| `~/.reel/takes` | Legacy hidden take library; moved into the recordings folder on the first run after upgrading |
| `~/Videos/reel/.reel-replay` | Hidden staging folder for replay saves; cleaned when the buffer starts |
| `~/Videos/reel/.reel` | Hidden project and telemetry sidecars for legacy MP4 takes |

A bundle is the normal output. For normal takes `screen.mp4` is cursor-free
(saved replays keep the compositor pointer because they have no pointer log),
`input.jsonl` holds the pointer and shortcut events, and `capture.json` anchors
the first frame and marks new takes `raw` so the saved render keeps only the
capture, manual zooms, and cursor. By default the save pass publishes the bundle
only: History lists every recording once, `12` px apart as cards without
section titles. A bundle row has the take name, raw preview, compact `MP4` /
`GIF` / `MKV` tags for its rendered formats (with a count like `MP4 ×2` when a
format repeats), and a meta line showing **Not rendered** until exports exist,
otherwise duration, size, and relative time. Rendering stays attached to
that row instead of adding another History row. Activating the bundle opens it
in the editor, where exporting publishes MP4 or GIF files; its menu's **Play
video** plays the saved render, **Edit** opens the bundle, **Share** (or `u`)
sends the rendered video directly to LocalSend through `omarchy share file`,
**Rename** renames the bundle and its rendered outputs together, and **Delete**
trashes both. **Share** and drag are available once a render exists; an
unrendered bundle shows a toast asking for a render first instead of sending the
raw capture. Copy path copies the primary rendered file, or the bundle path
when unrendered. Drag and drop also yield the panel across monitors and empty
its input mask so the drop reaches the target window. `reel recent --json`
still carries the outputs in each bundle's `renders` array and their
`bundlePath` points back to the source bundle.
**Open editor after saving** is on by default, so the editor opens as soon as
the bundle is saved. Turn it off to leave the take in history. `render.json` in an older bundle records a video a previous version
rendered automatically, so `reel play <take>` plays the rendered video (or the raw capture
before one exists); `reel edit <bundle>` opens it in the editor; `reel edit` with no bundle opens the empty editor window. Without the
editor package the bundle is still saved, and `reel play` plays its raw capture. Keyboard events use the
bundle's `CLOCK_MONOTONIC` clock; an older take whose key log was stamped with
wall-clock time is shifted onto the take clock when it opens, using
`screen.mp4`'s save time and duration, so its shortcut pills still appear.

Manual zoom stays live while a bundle records. Hyprland magnifies the screen,
but the capture mirror stays at 1× and `capture.json` marks the take with
`manual_zoom`. The rigid camera pins the point under the pointer to the crop
centre (clamped at the monitor edges), so the pointer and click events in
`input.jsonl` stay in that same video-pixel space.
The recorder writes `project.json` with the zoom intervals as editable manual
zooms; the editor applies them, so they can be moved, resized, or removed, and
draws the synthetic cursor for the whole take. Older takes that marked their
intervals `baked` already contain the zoom in `screen.mp4`; the editor shows
those intervals but does not apply them again. New takes record `auto_zoom:
false` and start without click zooms; they are added with **Regenerate zooms**.
The legacy hidden `.reel` sidecars below still describe MP4 takes saved before
bundles.

If `XDG_RUNTIME_DIR` is unset, the runtime files live under
`~/.local/state/omarchy/reel/run` instead. The default output folder follows
the XDG Videos directory, so it may not be `~/Videos`.

On the first run after the upgrade, Reel renames the old `~/Videos/Reel` folder
to `~/Videos/reel` once. Takes, their sidecars, and history thumbnails move with
it; a custom recordings folder is left alone.

Every take is a `.reel` bundle named `<prefix>-YYYY-MM-DD_HH-MM-SS.reel/`.
`screen.mp4` is the cursor-free capture, and the bundle holds `capture.json`,
`input.jsonl`, `thumb.jpg`, the optional camera track, and `project.json` when
the recorder wrote one. While a take is being recorded and saved its capture is
a hidden file inside the bundle; the bundle appears in history at the end of the
save pass. An empty prefix uses `reel-`; repeated names get `-2`, `-3`, and so
on. JPEG previews are kept in `~/.reel/previews`, not in the cache directory and
not beside the recordings, so clearing the cache no longer removes history
thumbnails. Previews written by older Reel versions, including ones left in
`$XDG_CACHE_HOME/reel/previews`, are moved into that folder on the first run
after upgrading. Previews lost before that change are rebuilt from the
recording: the panel runs `reel thumbnails` when History opens. Removing a take
also removes its preview, even when the recording was already deleted from
disk.

## Optional Hyprland shortcuts

`install.sh` can add these to `~/.config/hypr/bindings.lua`. Answer `y` at the
prompt, run the installer with `--yes`, or add the marked block yourself and
run `hyprctl reload`. Use `--no-binds` to skip them. The generated binds use
key names, so they follow the active keyboard layout.

| Shortcut | Action |
| --- | --- |
| `Super + R` | Start or stop a take |
| `Super + Shift + R` | Open or close the Reel panel |
| `Super + Alt + O` | Pause or resume |
| `Ctrl + Alt + =` / `Ctrl + Alt + -` | Zoom in / out during a take |
| `Ctrl + Alt + 0` | Reset zoom to 1× |
| `Ctrl + Alt + 8` | Toggle between 1× and the zoom depth |
| `Ctrl + Scroll` | Zoom in / out during a take (built in) |
| `Ctrl + Alt + Scroll` | Zoom in / out during a take, from the optional block |
| `Ctrl + Alt + ←/→/↑/↓` | Pan the zoomed view during a take (hold to keep moving) |
| `Ctrl + Alt + Shift + ←/→/↑/↓` | Pan three times as far |

The full block, ready to copy, is in [Hyprland bindings](bindings.md).

Re-running the installer replaces the marked block, so an install from before
the zoom commands gains them at the next run. It does not touch the rest of the
file.

## Manual zoom

Manual zoom is enabled by the **Manual zoom** setting (on by default) and only
acts while a take is recording. It does not need a pointer toggle: the pointer
stays visible while you record. Hyprland draws a software pointer into the
magnified live view; Reel's Hyprland capture plugin keeps it out of the captured
buffers and copies the unzoomed scene, so `screen.mp4` stays cursor-free at 1×
and the editor applies the zoom. Manual zoom needs that plugin; the
editor package installs it under `/usr/lib/reel`, and a development checkout can
build it with `scripts/install-capture-plugin` (or `editor/plugin` by hand) into
`~/.local/lib/reel`. Without the
plugin the CPU fallback hides the compositor pointer for the whole take. A 0.56
plugin build keeps the zoom baked into `screen.mp4`; those intervals stay
read-only in the editor.
A monitor take uses the portal capture path for manual zoom only when that
monitor already has a saved portal source in
`$XDG_STATE_HOME/omarchy/reel/portal-<monitor>.token`. Reel never opens the
system screen-share picker on its own: without a saved source the monitor
records directly through KMS and manual zoom is off for that take. An older
shared `portal.token` does not record which output it selected, so monitor
takes do not reuse it. To choose a portal source for a monitor deliberately,
focus that monitor and run `reel start --target portal` once; the selected
source is then stored under that monitor's token and later monitor takes use
portal capture for manual zoom without opening the picker. With no focused
monitor, `--target portal` uses the shared token, as for a headless output. Manual zoom on a window or area take records at 1×. Pausing or stopping
resets the view to 1×. The recorder writes each live interval into the bundle's
`project.json`; the editor applies them and draws the synthetic cursor for the
whole take. During an applied manual zoom it follows the recorded pointer
directly, including a pinch or key pan, so the cursor stays on the zoom target.
The recorder marks the follow camera with `manualZoomRigid:true`, and the editor
pins the recorded pointer to the frame centre with the same edge clamp. Older baked takes
keep the interval gate. Zoom depth, follow mode, and pan step have no panel
rows; they stay config-only.

- Touchpad pinch zooms at the pointer and is registered when a take starts.
  Once zoomed in, a pinch that reads as a pan moves the viewport instead.
- `Ctrl + Alt + =` / `-` step by 0.25×, `Ctrl + Alt + 0` resets, and
  `Ctrl + Alt + 8` toggles between 1× and the zoom depth.
- `Ctrl + Scroll` zooms in and out the way the pinch does: each notch moves a
  shared target and a 16 ms in-compositor timer eases the applied factor toward
  it. Reel registers the binds for the take only, so Ctrl+scroll keeps its
  normal meaning in applications outside a take. `Ctrl + Alt + Scroll` steps by
  0.15× per wheel event when the optional shortcut block is installed.
- Scale changes share one critically damped spring: wheel notches, key steps,
  pinch, toggle, and reset move a target, and a 16 ms timer advances the spring.
  The half-life is 110 ms for a wheel notch, 150 ms for a key step, 60 ms for a
  pinch, and 160 ms for reset. A new input changes only the destination and
  keeps the momentum; a reversal stops the old motion cleanly instead of
  overshooting. The engine fallback, used only when the compositor controller is
  not installed, uses the same shape with the older 180/260 ms half-lives.
- `zoomFollow` is `follow` by default and has no panel row. `follow` is the
  attached rigid camera: the point under the pointer is pinned to the middle of
  the frame, the view follows the pointer, and the pointer stays visible during
  the take. The capture plugin keeps the software pointer out of the recorded
  buffers. Moving the pointer pans the view.
  `reel config set zoomFollow push` opts into the detached camera that holds
  the frame still and pans only when the pointer reaches the edge.
- Manual zoom owns the camera while it is above 1×. An automatic timeout may
  not reset it; only `Ctrl + Alt + 0`, or stepping manually back to 1×, returns
  control to the automatic camera. The editor's click zooms are a separate
  keyframe path and never touch the live compositor factor.
- Zoom depth is 2× by default. `reel config set zoomMax 1.5` (or `2.5`, `3`)
  changes it; pinch, keyboard steps, and the toggle all stop at that depth. The
  engine clamps to 1×–4× regardless. Raising or lowering the depth never snaps
  an existing zoom back on its own.

### Panning

The default camera is **follow** for monitor, window, and area takes. While
zoomed, Hyprland keeps the camera attached and **rigid**: the point under the
pointer is pinned to the middle of the frame, the view follows the pointer, and
the pointer stays visible while recording. The capture plugin keeps the software
pointer out of the recorded buffers. Moving the pointer pans that view. The
spring smooths the zoom depth, and the camera moves with it as the frame glides
in. The editor applies the same rigid centering to the recorded keyframes, so
the applied zoom stays on the live result.

Set `zoomFollow push` for the stable detached camera instead. The frame holds
still while the pointer moves and pans only when the pointer reaches the edge,
so the picture never chases every mouse move.

Portal captures keep the camera detached because their output geometry is not
stable. Pinch zoom still works there; panning does nothing for a portal take.

- `Ctrl + Alt + ←/→/↑/↓` pans from the keyboard in **follow** mode. A tap pans
  the view about 60 px at the default 2× (`reel config set panStep 30` or `120`
  changes it), holding keeps panning at a steady speed, and `Shift` covers three
  times as much. The attached camera moves the crop with the pointer, so a step
  pans by the same amount at every depth. A hold stops as soon as the zoom
  returns to 1×. The push camera has no attached pan; move the pointer to the
  edge to pan.
- Panning never changes the zoom factor, so the depth stays locked.
- The pan target is clamped to the recorded monitor, so the view cannot walk off
  the capture. The compositor additionally clamps it to the monitor.
- Returning to 1×, pausing, or stopping restores the detached camera, which is
  the normal desktop state.
- In **follow** mode, a pinch that reads as a pan uses the same attached pointer
  movement and camera, so gesture zoom and manual pan do not fight each other.
  In push mode a pinch only zooms.

The keyboard and scroll bindings come from the optional shortcut block. Pinch
does not. If the user already had a two-finger pinch gesture, Hyprland rejects a
second one, so Reel removes it for the take, records that it did, and runs
`hyprctl reload` when the take ends to restore the binding from the user's
config.

## Troubleshooting

Start with the diagnostics and the recorder log:

```sh
reel doctor
reel status
tail -f "${XDG_RUNTIME_DIR:-$HOME/.local/state/omarchy/reel/run}/reel/reel.log"
```

- **`reel: command not found`** — run the installed plugin's `bin/configure`,
  or add `~/.local/bin` to your `PATH`.
- **The bar says the native engine is missing** — the plugin is built for
  linux-x86_64. Reinstall it, or build the engine for your machine and place it
  at the plugin's `bin/reel-native`. See [Development](development.md).
- **The panel does not appear after an update** — restart the shell:
  `omarchy-restart-shell`.
- **The installer stopped at `== Reel: plugin ==`** — older builds exited
  silently when `omarchy-shell` was not running. Update to the current installer
  and re-run it; it now finishes the install, restarts the shell, and verifies
  the plugin afterwards. If the shell still cannot answer, it exits with the
  failing command and the `omarchy plugin enable` line to run.
- **The picker does not open** — `omarchy-capture-region` or `slurp` is
  missing. `reel doctor` lists what it found.
- **`reel start` refuses to start** — it validates the output folder and audio
  devices before opening the picker. Check `reel output` and the error shown in
  the panel.
- **A take is recording with the CPU fallback** — `gpu-screen-recorder` is
  missing or could not capture this GPU, so Reel is using `wf-recorder`.
  `reel doctor` and the take's `capture: backend=...` log line confirm it.
  Pause/resume, portal targets, and resolution limits are unavailable on that
  path; a GPU take uses them again.
- **Takes fail on a headless output** — KMS capture only sees real DRM
  connectors, so a headless output has nothing to capture. Reel detects an
  output missing from `gpu-screen-recorder --list-capture-options` and records
  through the desktop portal instead: choose the output in the system dialog,
  and an area take becomes a full-output take. If the portal is unavailable,
  enable xdg-desktop-portal screen sharing or use a physical output. To skip the
  picker entirely, run `reel start --target portal`. Portal capture needs
  `gpu-screen-recorder`; the CPU fallback cannot use it.
- **A save-pass effect has no pointer data** — pointer telemetry could not read
  `/dev/input`. Add your user to the `input` group and log in again. The reason
  is written to the log and the take stays usable.
- **The click ring does not appear** — it is built by the editor from the same
  telemetry as click zooms, so the Cursor panel's **Effect** must be **Circle**
  and `/dev/input` must have been readable during the take. A drag,
  hold, or click outside the capture does not qualify. If the ring render
  itself failed, the log says so and the take is published without the ring
  rather than losing the camera or the footage.
- **A take has no audio** — desktop audio is off by default, the same as
  Omarchy's own screen recorder. Turn it on in Settings → **Recording** →
  **Desktop audio**. Takes shorter than 0.8 seconds are saved silent rather
  than failing the loudness pass. For longer takes, check that the selected
  desktop-output or microphone source exists.
- **Zoom shortcuts do nothing** — zoom only acts while a take is recording, and
  the `Ctrl + Alt` binds are optional: re-run `install.sh` after an update and
  accept the shortcut prompt (or add the block by hand). Touchpad pinch does
  not need a bind. Check that **Manual zoom** is on in Settings → **Recording** → **Effects**.
- **Pinch stops working after a take** — Reel unsets its gesture when the take
  ends. If a custom pinch binding was overridden for the take, the config is
  reloaded to restore it; if it is still missing, run `hyprctl reload`.
- **The live preview is black** — the panel uses the compositor's screencopy
  support (`wlr-screencopy` or `ext-image-copy-capture`). On Hyprland this
  should work; restart the shell if the panel was loaded before the compositor
  was ready.
- **The save pass failed** — the original recording is kept and the error is
  written to the log. A take recorded with a countdown stays under an
  `-untrimmed` name, and history skips it, until the trim succeeds; the error
  names the file so the overlay footage is never offered as an ordinary take.
  A countdown take started by an older Reel and stopped after an engine update
  is moved to the same `-untrimmed` name before the save pass runs.
  If the recordings folder is read-only and that move is denied, Reel leaves the
  raw file at its ordinary name but records it as withheld, so history and Share
  skip it. The entry clears, and the file moves aside, on the first check after
  the folder is writable again.
  `reel doctor` checks the tools used by the save pass.

## Uninstall

From the installed plugin directory:

```sh
~/.config/omarchy/plugins/io.github.omacom.reel/bin/uninstall
omarchy plugin remove io.github.omacom.reel
```

`bin/uninstall` removes only the `~/.local/bin/reel` link and the marked
shortcut block, and stops an armed replay buffer first. Recordings, settings,
and runtime state are untouched.
