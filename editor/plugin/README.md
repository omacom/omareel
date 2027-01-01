# Reel capture exclusion

`reel-capture-exclude` renders `reel-` layer-shell namespaces on the display
after Hyprland has copied the scene for capture. No pixel reconstruction or
redaction is involved. No plugin configuration is required.

## Build and install

Run `bin/build`, or configure the application with
`-DREEL_BUILD_HYPRLAND_PLUGIN=ON` (the default). When `pkg-config hyprland` is
available, CMake builds `build/plugin/reel-capture-exclude.so` and its adjacent
`.so.hash` file. The plugin can also be built separately:

```sh
cmake -S plugin -B /tmp/reel-nested/plugin-build -G Ninja
cmake --build /tmp/reel-nested/plugin-build
```

From a checkout, `scripts/install-capture-plugin` does that against the running
Hyprland and installs the `.so` and its hash to `~/.local/lib/reel/`, where the
recorder looks when the editor package is not installed.

The application remains C++17; this Hyprland 0.57 plugin requires C++26 and a
compiler compatible with the compositor. Headers default to `/usr/include/hyprland`.
A private include-directory symlink takes precedence over stale copies under
`/usr/local/include`. `REEL_HYPRLAND_HEADERS` selects another matching header
tree when building the standalone plugin. Rebuild after updating Hyprland.

CMake installation and `pkg/PKGBUILD` install both files under `/usr/lib/reel/`.

The plugin can be built for more Hyprland versions at once:
`-DREEL_EXTRA_HYPRLAND_SDKS=<prefix>[;<prefix>…]`, each prefix holding
`include/hyprland` and the `include/aquamarine`, `include/hyprutils` and
`include/hyprgraphics` that Hyprland was built with (unpacked from those
packages). Each such build goes to `hyprland-<version>/` beside the main one, and
installs to `/usr/lib/reel/hyprland-<version>/`. The Omarchy package builds one
for Hyprland 0.56.2 while Omarchy's stable channel runs it; the source keeps the
0.56 interfaces behind `REEL_HYPRLAND_MINOR`, which CMake sets from the
headers' `version.h`. Drop those `#else` branches with 0.56.

The application checks the sidecar commit against `hyprctl -j version` before
loading. It searches an explicit `REEL_PLUGIN_PATH` first (an explicit missing
path forces fallback), otherwise the builds in the executable's `plugin/`
directory and then in the installed path, and loads the first whose commit matches. It does not unload the plugin after recording. With
`ecosystem:enforce_permissions` enabled, Hyprland shows a one-time permission
dialog; refusal leaves the application in fallback mode.

## Hooks and state

Each build loads only on the Hyprland commit it was compiled against. The code
follows Hyprland 0.57.1 (`acc1aa0bfd4bd575dcb0f76c35ccf12b660a1ab9`; 0.57.0 has the
same interfaces). References below are relative to that source tree.

* `src/render/Renderer.cpp:1016`: hook `IHyprRenderer::renderLayer` to omit matching
  layers, including popups, when that monitor's `needsACopyFB()` is true or the
  render context is a workspace capture (`m_renderingCapture`).
* `src/pointer/PointerManager.cpp:736`: hook
  `CPointerManager::renderSoftwareCursorsFor` to omit the software pointer from
  the scene while `needsACopyFB()` is true. The hook still advances an animated
  cursor surface, so cursor clients keep receiving frame callbacks. This hook is
  0.57-only; the 0.56 build skips it.
* `src/render/OpenGL.cpp:2391`: hook `saveBufferForMirror`, call the original,
  then draw visible TOP and OVERLAY surfaces immediately into the restored main
  framebuffer. When the compositor is using the software pointer
  (`softwareLockedFor()`), draw the cursor there too, from the public cursor
  texture and box. `renderSoftwareCursorsFor` queues a pass element, and the pass
  list has already been rendered by this point, so it cannot be used for this
  draw. When the compositor zoom is above 1x, copy the unzoomed monitor box into
  the mirror instead of the caller's zoomed box: the display blit still zooms,
  while the capture stays at 1x for the editor to apply the recorded zoom.
  Layer ordering and popup traversal follow
  `src/render/Renderer.cpp:1337` and `src/render/Renderer.cpp:1091`. Geometry,
  subsurfaces, clipping, fade alpha and visibility (mapped, accepting input,
  alpha above zero) follow `renderLayer`. Blur is disabled for these display-only
  surfaces.
* `src/render/OpenGL.cpp:834` and `:887` place this draw between capture-copy and
  the final-shader display blit. `src/render/gl/GLFramebuffer.cpp:48` gives a
  framebuffer with a mirror texture two draw buffers, and binding it again does
  not reset them. The hook saves their complete GL state, selects only
  `GL_COLOR_ATTACHMENT0`, and restores it afterwards, so the mirror attachment
  stays clean too.

Hyprland's own `no_screen_share` rule still draws a black box over the layer in
monitor captures (`src/managers/screenshare/ScreenshareFrame.cpp:272`); only
workspace captures omit it (`src/render/Context.cpp:37`).

Two necessary implementation details:

* The render context's `fakeFrame` is not passed to `renderLayer`, so the layer
  hook uses `needsACopyFB()` alone. Consequently compositor snapshots taken while
  that predicate is true also omit matching layers. Reel applies `no_anim`
  before mapping its countdown overlay; the countdown shares the `reel-` namespace.
  This avoids the unmap snapshot created at `src/desktop/view/LayerSurface.cpp:270`.
  The app disables its retired named rules before installing new animation rules:
  Lua updates merge effects on existing names.
* Immediate surface drawing with the final screen shader enabled dereferences
  the texture's image description, which surface textures can lack. `end()` only
  enables `ctx.m_gl.applyFinalShader` after the mirror copy, but the hook clears
  it for its draw anyway and restores it. Draw buffers are restored by a scope
  guard, and the render data (clipping, UVs, filtering) by the context's
  `saveDrawState()`. Damage, final damage, and the render pass are not modified.

Hyprland's `CFunctionHook` only patches x86-64 code; on any other architecture
`hook()` returns false (`src/plugins/HookSystem.cpp:147`). On aarch64 the plugin
hooks the same two functions itself with `Arm64Hook.hpp`: the first instruction
becomes a branch to a page within branch range, which jumps on to the hook and
holds a trampoline that runs the moved instruction and continues in the
original. PC-relative instructions are refused rather than relocated. A `bti c`
or `paciasp` landing pad stays where it is and the instruction after it moves;
for `paciasp` the return address is authenticated before the hook and signed
again for the original, and a BTI-guarded page stays guarded. In Omarchy's
aarch64 0.56.2 and 0.57.1 builds both functions start with `stp x29, x30, [sp, #-N]!`.
`test_arm64hook` runs under ctest on aarch64. From x86-64 it can be built with
clang against an Arch Linux ARM sysroot and run with `qemu-aarch64-static -cpu max`,
which enforces BTI and PAC.

Initialization rejects a different running commit or anything other than one
symbol match for each hook. Partial installation rolls back; exit unhooks both
functions. Monitor/layer lists are traversed through weak pointers and visibility
is checked at draw time. There is no retained per-monitor state.

The plugin looks up the hook targets through `/proc/<pid>/exe` and `dlsym`
instead of Hyprland's `findFunctionsByName`, which canonicalizes
`/proc/self/exe` and fails after an in-place compositor update leaves the
running binary unlinked. A session can still load the plugin until the next
Hyprland restart.

```sh
hyprctl reel-exclude status
hyprctl reel-exclude cursor
hyprctl reel-exclude capture
hyprctl reel-exclude add my-display-overlay-
hyprctl reel-exclude remove my-display-overlay-
```

`capture` lists the active compositor screencast source rectangles with their
logical position, physical size, and scale. The recorder reads it after a
desktop-portal take produces its first frame so pointer telemetry and manual
zoom keyframes use the monitor, window, or region the portal actually selected.
Older 0.56 plugin builds return an empty list.

The JSON status contains version, `built_hash`, `unzoomed_capture`,
`cursor_exclusion`, prefixes, and
each monitor's `capturing` predicate and visible matching layer count. `cursor`
returns `{"version":2,"visible":bool,"surface":bool}`, where `visible` is false when there is
no client cursor surface (such as a fullscreen game hiding the pointer) or the
pointer is hidden by `cursor:invisible` or input capture. `surface` reports
whether the client supplies a cursor surface independently of the recorder's
`cursor:invisible` fallback. Hyprland's own hide
conditions (`cursor:hide_on_key_press`, `cursor:inactive_timeout`,
`cursor:hide_on_touch`, `cursor:hide_on_tablet`) are ignored: the recorder
records the visibility timeline so the editor hides its synthetic cursor in
games and other clients that hide the pointer, while the editor's own Hide
when idle setting controls idle hiding. The recorder requires version 2 and
ignores older replies, so a session that has not reloaded the new plugin still
keeps the synthetic cursor visible instead of hiding it on key presses or idle
timeouts.
`unzoomed_capture` is true for the 0.57 build; the 0.56 build keeps the zoom
baked into `screen.mp4` and reports false. `cursor_exclusion` is true for the
0.57 build, which keeps software cursors out of capture buffers; the 0.56 build
reports false and the recorder hides the compositor pointer as a fallback.
`capturing` is an
instantaneous `needsACopyFB()` value; it can be false between individual capture
requests. Add/remove arguments are literal prefixes, without glob syntax. Keep
`reel-` enabled for application integration. Custom excluded layers should use
TOP/OVERLAY and `no_anim` too.

## Limits and verification

Software cursors (including zoom) are kept out of the capture copy and redrawn
above these layers on the display only. Mirror outputs of the recorded monitor
omit the layers. The gsr backend ignores this
plugin, so Reel uses fallback placement with that backend. Display-only
layers are drawn above the already-composited scene and do not blur it.

The aarch64 hook has its own test, `test_arm64hook`, run by ctest on aarch64; it can
also be built from x86-64 with clang against an Arch Linux ARM sysroot and run with
`qemu-aarch64-static -cpu max`, which enforces BTI and PAC.

Never experiment with loading or unloading this plugin in a working desktop session.
