# reel editor commands

## Name

`reel edit`, `reel export`, `reel probe` — edit and export polished Omarchy screen videos.

## Synopsis

```text
reel edit [BUNDLE.reel]
reel export BUNDLE.reel -o OUTPUT.mp4|OUTPUT.gif [options]
reel probe BUNDLE.reel
```

## Description

The public commands live on the recorder's `reel` CLI; `reel export` and `reel probe`
forward to the editor package's internal Qt binary, and `reel edit` launches it detached
on the current workspace. `reel edit` with no bundle, or the panel's `e` action when
there is no take, opens the empty editor window.
Recording belongs to the Reel panel and the Go engine (`reel start`, `reel stop`, `reel toggle`);
the editor does not start a second recorder.
The panel's Go recorder omits the system cursor and stores raw input events beside the video so
the editor and exporter can render cursor motion and click zoom non-destructively. Manual zoom
stays live on screen while `screen.mp4` stays at 1×; the recorder stores its intervals in the
project so the editor applies them once and keeps them editable.

## Recording

Recording belongs to the Reel panel and the Go engine (`reel start`, `reel stop`,
`reel toggle`). The editor only opens, edits, and exports `.reel` bundles: it has no
record command or capture path. The panel writes the same `~/.config/omarchy/reel.json`
the editor reads.

## Open recording window

With no bundle argument, the editor opens its full window with **Open recording…** and
**Show recordings**. **Open recording…** uses the desktop file chooser for a `.reel` bundle;
choosing one starts the editor for that bundle. Its Wayland app id is `reel`.

The Reel panel owns recording, the countdown overlay, the webcam corner overlay, and the
Hyprland capture-exclusion plugin. The editor only opens or edits a bundle.

### `reel edit [BUNDLE]`

Opens an `.reel` bundle (or the empty window without one). Changes autosave to `project.json` after 500 ms and may also be
saved immediately with `Ctrl+S`.

Legacy `.omareel` and `.omarecord` bundles remain supported, including bundles under
`~/Videos/omareel` and `~/Videos/omarecord`; those folders are merged into
`~/Videos/reel` on first use. The old `reel/settings.json`,
`omareel/settings.json`, and `omarecord/settings.json` remain read-only migration
sources for `outputDir` and capture settings; new saves write
`~/.config/omarchy/reel.json` alone. The retired `omareel`/`omarecord` command
names are not installed; use `reel` and `reel edit`.

### `reel export BUNDLE -o OUTPUT`

Exports `.mp4` or `.gif` through the editor exporter. Common options are `--fps N`, `--width W`, and `--quality LEVEL`.
Quality may be `low`, `medium`, `high`, `best`, `web-low`, `web-high`, `social`, or `studio`.
GIF-specific overrides are `--gif-fps N` and `--gif-width W`.
Add `--timing` to print average decode wait, upload, render, readback, encoder-write, and
end-to-end throughput measurements.

### `reel probe BUNDLE`

Prints JSON containing source duration, frame rate, dimensions, input-event counts, and the
auto-generated zoom summary.

## Editor keys

| Key | Action |
| --- | --- |
| `Space` | Play/pause |
| `Left`, `Right` | Previous/next frame |
| `Shift+Left`, `Shift+Right` | Back/forward one second |
| `S` | Split at playhead |
| `Z` | Add a zoom of up to two seconds at the playhead |
| `I` | Insert a video at the playhead |
| `Delete` | Remove the selected time range, selected zooms, or selected clip |
| `Backspace` | Remove the selected time range |
| `Ctrl+Z`, `Ctrl+Shift+Z` | Undo/redo |
| `Ctrl+S` | Save |
| `Ctrl+E` | Export |

The timeline fits the full recording at 1×. Scroll either wheel axis or touchpad axis to zoom
around the pointer, up to 16×; right-button drag pans the zoomed timeline. The bottom toolbar's
zoom controls keep the visible center in place. Click or drag
on the ruler or video row to seek; scrubbing pauses playback. The video row shows frame
thumbnails sampled from each clip's source interval. Clicking a clip also selects it, and
Ctrl+click selects it without seeking; Ctrl+click it again, click empty video-row space, or press
Escape to deselect it. Ctrl+drag moves its source window, and the selected clip's trim handles
can be dragged to trim. Double-click open space in the zoom row to add a zoom there: up to two
seconds, shortened or moved back to fit before the next zoom.
Shift+drag on the ruler or video row selects a time range. Drag either orange range handle to
adjust it and preview that endpoint. Seeking and Space playback stay inside the range; playback
stops at its end and restarts at its start. Press Delete or Backspace to cut the range and join
the remaining footage, or Escape to clear it.

## Clip layouts

Each clip has a layout, chosen in the Clip panel or from the menu on the clip's label:

- **Screen & camera** shows the screen with the camera bubble set up in the Camera panel.
- **Camera** shows the webcam full screen, for a talking-head intro, outro, or aside.
- **Screen** shows the screen without the bubble.

To open on a talking head, move the playhead to where the screen part starts, press `S`, select
the first clip, and choose Camera. Camera clips show webcam frames on the timeline. Moving between
layouts animates over half a second at the start of the next clip: the bubble grows into the full
frame, or shrinks back into its corner. The Camera panel's Full screen setting picks how camera
clips look: **Fill frame** covers the whole canvas with the uncropped webcam, and **Square + blur**
keeps a centred square over a blurred copy of the camera. Camera clips show the webcam even with
the bubble switched off.

## Inserted videos

Press `I`, click the film button beside the scissors, or use **Insert video at playhead** in the
Clip panel to add a video file (MP4, MOV, MKV, WebM) to the timeline: a demo, a retake, or a
clip exported from another Reel recording. The video is copied into the bundle's `media/`
directory (reflinked where the filesystem allows, so it takes no extra space) and placed at the
playhead, splitting the clip there. Inserted clips play with their own sound, cut in and out
without a transition, and show no cursor, zooms, keystrokes, or camera.

Select an inserted clip to choose how it meets the frame: **Fit** shows all of it over a blurred
copy of itself, **Fill** covers the frame, and **Framed** places it in the frame over the
background, like the screen. Trim, split, speed, and delete work as for other clips; **Move
earlier** and **Move later** move it past its neighbour. Recording clips keep their order. If an
inserted video goes missing from `media/`, its clip is marked Missing and export stops until it
is restored or deleted.

## Project bundle

The bundle directory contains `screen.mp4`, its `screen.mp4.ts` first-frame timestamp,
`capture.json`, `input.jsonl`, `thumb.jpg`, and `media/` with any inserted videos.
`project.json` is created on first open, except for a take recorded with live manual zoom:
the recorder writes that project with editable manual zoom intervals, and the editor applies
them while drawing the synthetic cursor for the whole take. Older takes may mark those
intervals `baked` because their video already contains the zoom; the editor shows them but does
not apply them. Video remains unchanged while clip, style, cursor, and zoom edits are stored in
`project.json`.

A bundle without `project.json` starts from the cursor and keystroke defaults in
`${XDG_CONFIG_HOME}/omarchy/reel.json`, the same file the Reel panel edits. Changing a cursor,
keystroke, or export-quality value in the editor writes it back there, so the panel shows the new
value when it opens and the next take starts from it. Export frame rate and size belong to the
take's project. Capture settings (audio, webcam, countdown, frame rate, quality, codec,
resolution, folder, and prefix) belong to the panel's Go recorder; frame rate,
quality, codec, resolution, and cursor are shared config keys rather than panel rows.

## Environment

- `REEL_PREVIEW_STATS=1` plays an opened recording and logs preview frame rate, average
  frame handling cost, and drops once per second.
- `REEL_EXPORT_ENCODER=nvenc|vaapi|x264` picks the MP4 export encoder (still falling back
  to libx264 when it does not work). By default export uses NVENC, then VA-API on an Intel or AMD
  render node (never NVIDIA's VA-API driver), then libx264, each GPU encoder probed first with
  one frame at the export size. `REEL_DISABLE_NVENC=1` skips NVENC.
- `REEL_EXPORT_DECODER=cuda|vaapi|software` picks how export decodes recordings. By default
  it decodes with CUDA when NVIDIA's driver is loaded and in software otherwise; VA-API decoding
  is opt-in because reading its frames back costs more than it saves. `--timing` reports the
  decoder and encoder used.
- `REEL_SCREENSHOT=/path/out.png` makes `reel edit` capture its own window with
  `QQuickWindow::grabWindow()` three seconds after loading, save the PNG, and quit. The
  no-argument open window supports the same capture flag.
- `REEL_SCREENSHOT_PANEL=background|shape|cursor|zoom|clip|camera|keystrokes|audio` selects an editor inspector
  before the debug capture.
- `REEL_SCREENSHOT_SIZE=1440x900` sets the debug-capture window dimensions.
- `REEL_SCREENSHOT_HOVER_HANDLE=clip-right|zoom-left` forces the selected block's named
  trim handle into its hovered visual; `REEL_SCREENSHOT_DRAG_HANDLE` selects its dragging visual.
- `REEL_SCREENSHOT_SEEK=SECONDS` seeks the editor before capture
  (`REEL_SCREENSHOT_TIME` remains accepted for compatibility).
- `REEL_SCREENSHOT_PLAY_TO_END=1` first plays the last 1.5 s of the clip so the player reaches
  its end-of-media state before the seek; `REEL_SCREENSHOT_NO_PAUSE=1` seeks without pausing
  first, to exercise playing-state seeks after end-of-media.
- `REEL_SCREENSHOT_PROJECT_VALUES=JSON` applies path/value pairs through the editor before
  capture, for example `{"camera.rotation":180}`.
- `REEL_SCREENSHOT_VIEW=export|aspect|background-expanded|background-gradient-3|background-gradient-7|rail-tooltip|camera-proof` opens a transient
  editor surface before capture.

Example:

```sh
REEL_SCREENSHOT=/tmp/editor.png \
REEL_SCREENSHOT_PANEL=cursor \
REEL_SCREENSHOT_SIZE=1440x900 \
reel edit Recording.reel
```

## Files

- `${XDG_CONFIG_HOME}/omarchy/reel.json` stores the settings shared by the panel and the
  editor. The old `reel/settings.json`, `omareel/settings.json`, and
  `omarecord/settings.json` are migration sources.
- `${XDG_VIDEOS_DIR}/reel/` is the default bundle location.
- `/tmp/reel.log` is the opt-in recorder diagnostic log.

## Exit status

Status 0 means success, 1 is an expected no-recording/cancel condition or runtime failure, and
2 indicates invalid CLI usage, startup failure, or incomplete recording finalization.

`REEL_SCREENSHOT=/tmp/editor.png` grabs the editor window. Use
`REEL_SCREENSHOT_DELAY_MS` to override the default delay, and
`REEL_SCREENSHOT_KEEP_OPEN=1` to keep the window open after its debug grab.
