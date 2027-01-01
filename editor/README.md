# Reel editor

The native Qt editor for Reel. It is one half of this repository; the recorder
and Omarchy panel live at the repository root. Start with
[`../README.md`](../README.md) for the product, install, and keyboard shortcuts.

A `.reel` bundle opens here: `reel edit Recording.reel` or the panel's `e`
action. `reel edit` with no bundle opens the empty editor window (the desktop
entry runs the installed `reel-editor`). `reel export` and `reel probe` forward to the editor
package's internal Qt binary installed under `lib/reel`. The editor owns the
synthetic cursor, zooms,
click ring, framing, backgrounds, and MP4/GIF export. Recording belongs to
the Reel panel and the Go engine; with no bundle, the app opens its
empty editor window with **Open recording…** and **Show recordings**. `reel_core` also owns
`project.json` and the bundle contract, so the recorder and the editor meet only
at the bundle and `~/.config/omarchy/reel.json`.

## Install

The editor is a separate Arch package, not part of the Omarchy plugin:

```sh
omarchy-pkg-add reel
```

The plugin's `install.sh` runs this automatically when the editor is missing.
Prebuilt `x86_64` and `aarch64` packages are attached to every
[release](https://github.com/omacom/reel/releases). Build and install from a
checkout with:

```sh
./bin/build
./bin/install     # makepkg -fsi from pkg/
```

The retired `omareel`, `omarecord`, and `reel-editor` commands are not
installed: use `reel` for recording and the CLI and `reel edit` for the editor.
Old settings, recordings, presets, and bundles still migrate.

## Develop

```sh
./bin/build       # CMake + Ninja + corrosion
./bin/test        # ctest: QtTest, the Rust crates, and the golden corpus
```

The logic is Rust under [`crates/`](crates): `reel_core` is plain Rust, and
`reel_qt` exposes it to Qt Quick through CXX-Qt.

## Docs

| File | What it holds |
| --- | --- |
| [`docs/SPEC.md`](docs/SPEC.md) | The frozen engineering contract |
| [`docs/USAGE.md`](docs/USAGE.md) | Editor usage, overlays, and capture |
| [`docs/feature-parity.md`](docs/feature-parity.md) | What moved from the old C++ app |
| [`docs/rust-migration.md`](docs/rust-migration.md) | How the code is moving to Rust |
| [`docs/export-backpressure.md`](docs/export-backpressure.md) | Export queue and backpressure |

CI is the root workflow (`.github/workflows/build.yml`): the `package` job builds
and runs `./bin/test` against the packaged binary on both architectures.

## Credits

Interface icons are from Lucide, under the ISC license; the interface is set in
Inter, under the SIL Open Font License 1.1. All third-party notices are in
[`../licenses/`](../licenses/); see [`../THIRD-PARTY.md`](../THIRD-PARTY.md)
for the mapping.
