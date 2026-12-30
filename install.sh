#!/bin/bash
# Reel installer: verifies recorder dependencies, installs the editor package
# when missing, self-configures the engine, and enables the bar widget.
# Shortcuts are optional and never added unless you explicitly accept them.
# Idempotent; safe to re-run, including from the installed plugin directory.
# Refuses while a take is recording: the reload stops the telemetry listener.
#
# Usage: ./install.sh [--yes] [--no-binds]
set -euo pipefail

HERE="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
PLUGIN_ID="io.github.omacom.reel"
LEGACY_PLUGIN_ID="io.github.tahadx.reel"
CONFIG_HOME="${XDG_CONFIG_HOME:-$HOME/.config}"
PLUGIN_DIR="$CONFIG_HOME/omarchy/plugins/$PLUGIN_ID"
LEGACY_PLUGIN_DIR="$CONFIG_HOME/omarchy/plugins/$LEGACY_PLUGIN_ID"
BINDINGS="$CONFIG_HOME/hypr/bindings.lua"

YES=0
BINDS=1
for arg in "$@"; do
  case "$arg" in
  --yes | -y) YES=1 ;;
  --no-binds) BINDS=0 ;;
  -h | --help)
    sed -n '2,7p' "$0" | sed 's/^# \{0,1\}//'
    exit 0
    ;;
  *)
    echo "install.sh: unknown option: $arg" >&2
    exit 1
    ;;
  esac
done

ask() {
  # ask "question" -- true with --yes or an explicit yes. Empty/non-interactive
  # answers skip, so installing normally never changes Hyprland bindings.
  local prompt="$1" answer
  (( YES == 1 )) && return 0
  if read -r -t 30 -p "$prompt [y/N] " answer; then
    [[ "$answer" == "y" || "$answer" == "Y" ]]
  else
    return 1
  fi
}

have() { command -v "$1" >/dev/null 2>&1; }

# The editor package installs its Qt binary under lib/reel; it is invoked by
# `reel edit`/`export`/`probe` rather than installed as a public command.
editor_installed() {
  local candidate
  for candidate in \
    "${REEL_EDITOR:-}" \
    "$HOME/.local/lib/reel/reel-editor" \
    /usr/lib/reel/reel-editor \
    /usr/local/lib/reel/reel-editor; do
    [[ -n "$candidate" && -x "$candidate" ]] && return 0
  done
  return 1
}

echo "== Reel: dependencies =="
missing=()
for tool in ffmpeg ffprobe; do
  have "$tool" || missing+=("$tool")
done
# gpu-screen-recorder is the fast path; wf-recorder is Omarchy's CPU fallback.
if ! have gpu-screen-recorder && ! have wf-recorder; then
  missing+=("gpu-screen-recorder or wf-recorder")
fi
if ((${#missing[@]})); then
  echo "  missing: ${missing[*]}" >&2
  echo "  Install the missing packages with Omarchy's package installer: ${missing[*]}" >&2
  exit 1
fi
for tool in slurp mpv grim omarchy-capture-region omacut; do
  have "$tool" || echo "  optional tool missing: $tool"
done
echo "  ok"

# A plugin reload unloads the panel process that keeps `reel start` and its
# telemetry listener alive. The encoder would keep recording without pointer
# data, so auto zoom would stop for the rest of the take. Refuse instead.
if have reel; then
  current="$(reel status 2>/dev/null | head -n 1 || true)"
  case "$current" in
  Recording* | Paused* | Saving* | Starting*)
    echo "install.sh: Reel is ${current}. Stop the take before installing." >&2
    exit 1
    ;;
  esac
fi

echo "== Reel: editor =="
if ! editor_installed; then
  if have omarchy-pkg-add; then
    echo "  installing the editor package with omarchy-pkg-add reel"
    if ! omarchy-pkg-add reel; then
      echo "install.sh: omarchy-pkg-add reel failed." >&2
    fi
  else
    echo "  omarchy-pkg-add is not available to install the editor package."
  fi
fi
if editor_installed; then
  echo "  ok"
else
  echo "  Reel editor is not installed. Recording still works, but:"
  echo "    - a take cannot open in the editor"
  echo "    - manual zoom is off: the editor package ships the Hyprland capture plugin"
  echo "  Install it with: omarchy-pkg-add reel"
  # The editor is built from this checkout by `editor/bin/install`. This is the
  # one place that names its build packages, so a missing tool is reported here
  # instead of failing halfway through a makepkg run.
  EDITOR_PACKAGES=(
    ffmpeg qt6-base qt6-declarative qt6-multimedia qt6-svg libdrm hyprland
    xdg-desktop-portal cmake ninja pkgconf qt6-shadertools rust corrosion
  )
  missing_editor=()
  if have pacman; then
    while IFS= read -r package; do
      [[ -n "$package" ]] && missing_editor+=("$package")
    done < <(pacman -T "${EDITOR_PACKAGES[@]}" 2>/dev/null || true)
  fi
  if ((${#missing_editor[@]})); then
    echo "  Building it from a checkout instead also needs:"
    echo "    omarchy-pkg-add ${missing_editor[*]}"
  fi
  if [[ -d "$HERE/editor" ]]; then
    echo "  Then build and install the editor from this checkout:"
    echo "    (cd \"$HERE/editor\" && ./bin/install)"
  fi
fi

# Manual zoom's Hyprland plugin is part of the editor package. An editor
# package built without Hyprland's headers keeps the app but drops the plugin,
# and the take silently records at 1x, so say so here.
CAPTURE_PLUGIN=""
for candidate in "$HOME/.local/lib/reel/reel-capture-exclude.so" /usr/lib/reel/reel-capture-exclude.so; do
  if [[ -f "$candidate" ]]; then
    CAPTURE_PLUGIN="$candidate"
    break
  fi
done
if [[ -n "$CAPTURE_PLUGIN" ]]; then
  echo "  manual-zoom capture plugin: $CAPTURE_PLUGIN"
elif editor_installed; then
  echo "  manual zoom is off: the Reel capture plugin is missing."
  if [[ -d "$HERE/editor/plugin" ]]; then
    echo "  Build it from this checkout against this Hyprland:"
    echo "    \"$HERE/scripts/install-capture-plugin\""
  else
    echo "  Reinstall the editor package against this Hyprland: omarchy-pkg-add reel"
  fi
fi

echo "== Reel: plugin files =="
# The runtime files an installed plugin owns. Keep the modes explicit so the
# engine and helpers stay executable; the fingerprint keeps the installed build
# verifiable against the checkout.
RUNTIME_FILES=(
  manifest.json
  qml/Panel.qml
  qml/Service.qml
  qml/Countdown.qml
  qml/WebcamPreview.qml
  qml/Bridge.js
  qml/Model.js
  qml/GuardedInput.qml
  qml/CarryStart.qml
  bin/reel
  bin/reel-binds.lua
  bin/clipboard
  bin/configure
  bin/uninstall
  bin/reel-native
  bin/reel-native.fingerprint
  install.sh
  LICENSE
  THIRD-PARTY.md
  preview.png
)
if [[ "$HERE" != "$PLUGIN_DIR" ]]; then
  # Development path: a clone installs into the plugin directory Omarchy loads.
  # The marketplace/clone flow already has the files where they belong.
  missing=()
  for file in "${RUNTIME_FILES[@]}"; do
    [[ -f "$HERE/$file" ]] || missing+=("$file")
  done
  [[ -d "$HERE/licenses" ]] || missing+=("licenses/")
  if ((${#missing[@]})); then
    echo "install.sh: checkout is missing: ${missing[*]}" >&2
    exit 1
  fi
  mkdir -p -- "$PLUGIN_DIR/bin" "$PLUGIN_DIR/qml"
  for file in "${RUNTIME_FILES[@]}"; do
    mode=0644
    case "$file" in
    bin/reel-binds.lua) mode=0644 ;;
    bin/* | install.sh) mode=0755 ;;
    esac
    install -m "$mode" "$HERE/$file" "$PLUGIN_DIR/$file"
  done
  # Third-party notices travel with the installed plugin.
  rm -rf -- "$PLUGIN_DIR/licenses"
  cp -a -- "$HERE/licenses" "$PLUGIN_DIR/licenses"
  echo "  copied into $PLUGIN_DIR"
else
  echo "  already installed in $PLUGIN_DIR"
fi

# Clean legacy files from older plugin layouts in both development and installed
# copies. Older installs kept the UI files at the plugin root or under ui/,
# shipped the engine under bin/dist/, shipped the removed shortcut overlay, and
# copied agent instruction files into the tree.
rm -f -- "$PLUGIN_DIR/Panel.qml" "$PLUGIN_DIR/Service.qml" \
  "$PLUGIN_DIR/Countdown.qml" "$PLUGIN_DIR/ShortcutOverlay.qml" \
  "$PLUGIN_DIR/GuardedInput.qml" "$PLUGIN_DIR/Shortcuts.js" \
  "$PLUGIN_DIR/Bridge.js" "$PLUGIN_DIR/Model.js"
rm -rf -- "$PLUGIN_DIR/ui" "$PLUGIN_DIR/bin/dist"
rm -f -- "$PLUGIN_DIR/bin/shortcut-hook.lua"
rm -f -- "$PLUGIN_DIR/AGENTS.md" "$PLUGIN_DIR/CLAUDE.md"
rm -rf -- "$PLUGIN_DIR/.agents" "$PLUGIN_DIR/.claude" "$PLUGIN_DIR/.codex" "$PLUGIN_DIR/.gemini"
rm -f -- "$PLUGIN_DIR/.reel-dev-source"

# Import the legacy widget's shell.json settings with the new engine before
# removing the old plugin, which deletes that layout entry.
if [[ -x "$PLUGIN_DIR/bin/reel-native" ]]; then
  "$PLUGIN_DIR/bin/reel-native" --version >/dev/null 2>&1 || true
fi

# Reel moved from the personal tahadx plugin id to the omacom one. Remove the
# old plugin through Omarchy so its shell registration goes away too, then drop
# the directory as a fallback when the shell is unavailable.
if [[ "$LEGACY_PLUGIN_DIR" != "$PLUGIN_DIR" && -e "$LEGACY_PLUGIN_DIR" ]]; then
  if have omarchy; then
    omarchy plugin remove "$LEGACY_PLUGIN_ID" --yes >/dev/null 2>&1 || true
  fi
  rm -rf -- "$LEGACY_PLUGIN_DIR"
  echo "  removed legacy plugin $LEGACY_PLUGIN_ID"
fi

echo "== Reel: command line =="
"$PLUGIN_DIR/bin/configure"

echo "== Reel: plugin =="
# A development install just wrote the plugin files into the plugin directory
# after the shell started. Let the shell rediscover the directory before asking
# it about the new plugin id. With the shell down this is a no-op and the
# check below handles it.
omarchy-shell -q shell rescanPlugins >/dev/null 2>&1 || true
# `omarchy plugin list` asks the running shell for its registry. Installing
# from a TTY or another session can race a shell restart, and the command then
# exits nonzero. With `set -e` that used to stop the installer here with no
# message, before the shortcuts and shell restart steps. Record the failure,
# finish the install, and verify or enable the plugin once the shell is up.
SHELL_DOWN=0
if ! PLUGIN_LIST="$(omarchy plugin list 2>&1)"; then
  SHELL_DOWN=1
  echo "  omarchy-shell is not reachable yet:"
  if [[ -n "$PLUGIN_LIST" ]]; then
    printf '%s\n' "$PLUGIN_LIST" | sed 's/^/    /'
  else
    echo "    omarchy plugin list returned no answer."
  fi
  echo "  The shell restart below will load Reel; its state is checked then."
fi
if ((SHELL_DOWN == 0)); then
  state="$(printf '%s\n' "$PLUGIN_LIST" | awk -v id="$PLUGIN_ID" '$1 == id { print $2; exit }')"
  if [[ "$state" == "enabled" ]]; then
    echo "  already enabled."
  elif ! omarchy plugin enable "$PLUGIN_ID" --section right; then
    echo "install.sh: could not enable $PLUGIN_ID in the bar." >&2
    echo "  Start the shell with \`omarchy restart shell\`, then re-run this installer." >&2
    exit 1
  else
    echo "  enabled in the right bar section."
  fi
fi

echo "== Reel: shortcuts (optional) =="
# Update bindings that still point at the old tahadx plugin id even when the
# user asked not to touch the Reel shortcut block.
if [[ -f "$BINDINGS" ]] && grep -qF -- "panel = \"$LEGACY_PLUGIN_ID\"" "$BINDINGS"; then
  sed -i "s/panel = \"$LEGACY_PLUGIN_ID\"/panel = \"$PLUGIN_ID\"/g" "$BINDINGS"
  echo "  updated legacy panel id in $BINDINGS"
fi
if ((BINDS == 0)); then
  echo "  skipped (--no-binds)."
else
  BINDS_FILE="$HERE/bin/reel-binds.lua"
  if [[ ! -f "$BINDS_FILE" ]]; then
    echo "install.sh: missing $BINDS_FILE; re-run the installer from its checkout." >&2
    exit 1
  fi
  BIND_BLOCK="$(cat -- "$BINDS_FILE")"
  if [[ -f "$BINDINGS" ]] \
    && grep -qxF -- 'o.bind("SUPER + R", "Reel start/stop", "reel toggle")' "$BINDINGS" \
    && grep -qxF -- 'o.bind("SUPER + SHIFT + R", "Reel panel", { panel = "io.github.omacom.reel" })' "$BINDINGS" \
    && grep -qxF -- 'o.bind("SUPER + ALT + R", "Reel save replay", "reel replay save")' "$BINDINGS" \
    && grep -qxF -- 'o.bind("CTRL + ALT + equal", "Reel zoom in", "reel zoom-in")' "$BINDINGS" \
    && grep -qxF -- 'o.bind("CTRL + ALT + code:21", "Reel zoom in", "reel zoom-in")' "$BINDINGS" \
    && grep -qxF -- 'o.bind_hold("CTRL + ALT + code:113", "Reel pan left", "reel zoom-pan left --hold", "Reel pan left release", "reel zoom-pan --stop")' "$BINDINGS"; then
    echo "  Reel shortcuts are already present."
  elif ask "Add or update the optional Reel shortcuts?"; then
    mkdir -p -- "$(dirname -- "$BINDINGS")"
    if [[ -f "$BINDINGS" ]]; then
      cp -- "$BINDINGS" "$BINDINGS.bak.$(date +%s)"
      existing=$(sed '/^-- Reel: begin\./,/^-- Reel: end\.$/d' "$BINDINGS")
      printf '%s\n' "$existing" >"$BINDINGS"
    fi
    printf '\n%s\n' "$BIND_BLOCK" >>"$BINDINGS"
    if have hyprctl && [[ -n "${HYPRLAND_INSTANCE_SIGNATURE:-}" ]]; then
      hyprctl reload >/dev/null 2>&1 || true
    fi
    echo "  added. Super+R records, Super+Shift+R opens panel, Super+Alt+R saves a replay, Ctrl+Alt+=/- and Ctrl+Alt+Scroll zoom. Ctrl+Scroll also zooms without these binds."
  else
    echo "  not added. These are optional; if you want them, add this to"
    echo "  $BINDINGS and run \`hyprctl reload\`:"
    echo
    printf '%s\n' "$BIND_BLOCK" | sed 's/^/    /'
  fi
fi

echo "== Reel: shell =="
if ! omarchy restart shell; then
  echo "install.sh: the shell did not restart. Run \`omarchy restart shell\` to load Reel." >&2
  exit 1
fi
echo "  restarted."

# The plugin step above could not ask the shell anything. Now that it is up,
# finish that step rather than leaving a cloned plugin disabled, and fail
# loudly if the shell still does not answer.
if ((SHELL_DOWN == 1)); then
  if ! PLUGIN_LIST="$(omarchy plugin list 2>&1)"; then
    echo "install.sh: omarchy-shell is still not answering after the restart." >&2
    if [[ -n "$PLUGIN_LIST" ]]; then
      printf '%s\n' "$PLUGIN_LIST" | sed 's/^/  /' >&2
    fi
    echo "  Reel's files and command are installed, but the bar widget could not be enabled." >&2
    echo "  Start the shell and run: omarchy plugin enable $PLUGIN_ID --section right" >&2
    exit 1
  fi
  state="$(printf '%s\n' "$PLUGIN_LIST" | awk -v id="$PLUGIN_ID" '$1 == id { print $2; exit }')"
  if [[ "$state" == "enabled" ]]; then
    echo "  Reel is enabled."
  elif ! omarchy plugin enable "$PLUGIN_ID" --section right; then
    echo "install.sh: could not enable $PLUGIN_ID after the shell restarted." >&2
    echo "  Run: omarchy plugin enable $PLUGIN_ID --section right" >&2
    exit 1
  else
    echo "  enabled in the right bar section."
  fi
fi

echo
echo "Done. Click the Reel icon in the bar, or press Super+Shift+R if you added the shortcut."
