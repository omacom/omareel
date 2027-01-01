# MP4 export backpressure

The renderer must not accumulate the remainder of a video in RAM while FFmpeg
catches up. `QProcess::write()` accepts data into Qt's userspace buffer, and
`waitForBytesWritten()` signals **partial** progress, not that a frame has been
consumed. Waiting just once per frame bypassed the exporter's bounded queue.

The MP4 pipeline now has:

- Two queued rendered frames and two asynchronous GPU readback slots.
- One encoder worker that drains `bytesToWrite()` to zero before taking another
  frame. The process's buffer holds at most one submitted frame, not the
  remaining video. (The worker is Rust now, `crates/reel_core/src/export`,
  with `compat::qprocess::Process` keeping QProcess's buffering.)
- Short polling waits for cancellation, with a 30-second **no-progress** write
  deadline. A frame can take longer than that to transfer if bytes keep moving.
- GUI event processing while waiting for queue space or encoder shutdown, with
  the export GL context restored after processing events.
- An explicit finishing status until encoding and MP4 finalization succeed.
  The progress bar does not reach 100% just because rendering is complete.
- Explicit errors for write stalls, failed/crashed encoders, and finalization
  timeouts, including when FFmpeg writes nothing to stderr. Unfinished encoders
  are killed and reaped before temporary files are removed. Cancellation and
  encoder errors leave an existing destination untouched.

This bounds the application's frame backlog, not FFmpeg's codec reference
frames, lookahead, filter buffers, or thread allocations. At 4K those can still
use several GiB, but should not grow with video length. The GIF raw-file path
is unchanged by this fix.

## Frame handoff

For MP4 export on the OpenGL path, `ExportRenderer` converts the composited
RGBA frame to BT.709 limited-range NV12 with two small shader passes and reads
the planes back flipped as one tightly packed NV12 buffer (1.5 bytes per pixel
instead of 4). ffmpeg receives `-pix_fmt nv12` and only tags it, so the CPU no
longer converts RGBA to YUV per frame; NVENC also takes RGBA directly when the
RGBA path is selected (`REEL_EXPORT_RGBA=1`), avoiding swscale there too. NVENC
uses `p4` (medium), which on a 2880×1620 120 fps take was about 1.5× faster
overall than `p5`. On a machine where the context cannot create the two NV12
targets, the exporter silently falls back to the RGBA path; software rendering
and GIF export keep using RGBA. A 4.23 s 2880×1620 120 fps take that took
7.0 s to export with the old RGBA/`p5` path took 4.5 s with NV12/`p4` (CPU
time fell from about 41 s to 17 s).

## Encoder fallback

The encode worker is handed every encoder to try: the GPU encoder that passed
its one-frame probe at the export size (NVENC, else VA-API on an Intel or AMD
render node), then libx264. An encoder that exits before it has taken the first
frame (a device that will not open, a driver that refuses) is replaced by the
next one, which gets the same frame; nothing else is buffered for a retry. An
encoder that is still running when a write fails has stalled and is not
replaced, so the stall deadline and cancellation behave as above. The tests
below pin libx264 with `REEL_EXPORT_ENCODER=x264`.

## Tests (omadev only)

Use an owned nest and a canonical source path with a separate build directory.
A build cache made through another nest's HOME symlink cannot be reused as-is.

```sh
# Run from the repository root.
repo="$(pwd -P)"
omadev ensure 1 --owner reel-backpressure
omadev run 1 cmake -S "$repo" -B /tmp/reel-backpressure-build \
  -G Ninja -DCMAKE_BUILD_TYPE=Release -DREEL_BUILD_HYPRLAND_PLUGIN=OFF
omadev run 1 cmake --build /tmp/reel-backpressure-build -j 4
# Let GUI tests keep their requested window dimensions, instead of being tiled.
omadev hyprctl 1 eval 'hl.window_rule({name="reel-backpressure-test", match={class="test_editor"}, float=true})'
omadev run 1 env REEL_EXPORT_ENCODER=x264 ctest \
  --test-dir /tmp/reel-backpressure-build --output-on-failure --timeout 90
omadev run 1 env QT_QPA_PLATFORM=offscreen QT_QUICK_BACKEND=software \
  REEL_EXPORT_ENCODER=x264 ctest --test-dir /tmp/reel-backpressure-build \
  -R 'rust|exporter_smoke' --output-on-failure --timeout 90
omadev run 1 python3 "$repo/tests/tools/export-memory-proof.py" \
  /tmp/reel-backpressure-build/reel
omadev diff 1
omadev stop 1
omadev clean 1
```

The encoder pipe's cargo tests (`export::encoder_pipe` in reel_core, part of
the `rust` test) cover slow reads, byte integrity, a progressing frame exceeding
its stall timeout, blocked-write cancellation, silent failure, process death,
and finishing waits/timeouts/cancellation. `exporter_smoke` exercises a real
rate-limited encoder, cancellation with a full queue, cancellation during
finalization, silent failure, destination preservation, and temporary cleanup.
`editor` checks the actual QML finishing label and progress bar during export.

The memory proof generates its own 4K source, exports 5 and 20 seconds through
FFmpeg at half real-time input speed, samples exporter and process-tree RAM and
swap, and decodes both outputs with ffprobe to verify every frame. Its watchdog
stops its own process group above 1.5 GiB exporter memory, 6 GiB process-tree
memory, or a safety timeout. Logs, samples, and outputs remain under the printed
`/tmp/reel-memory-proof-*` directory. It refuses to run outside omadev.

## Verified on this machine

- All 13 CTest targets passed under nested Wayland/OpenGL.
- Pipe and export smoke tests also passed with Qt's software renderer.
- 5-second and 20-second 4K exports both settled at approximately 559 MiB exporter
  RSS, with zero exporter swap. Peak total process-tree memory was 5.0 GiB.
- A private copy of the previously stuck recording exported at its saved 4K,
  30 fps settings in approximately 35 seconds: 1,344 frames, 44.8 seconds of
  output (the project's clip runs at 2x speed). Exporter peak RSS was 593 MiB,
  zero swap, and total process-tree peak was approximately 5.2 GiB.

No installed binary, host desktop configuration, or original recording was
changed during these tests.
