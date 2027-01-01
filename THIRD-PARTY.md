# Third-party components

Reel's own code is MIT, see `LICENSE`. This file maps the third-party
components redistributed with Reel to their licenses and original license
texts shipped under `licenses/`.

## Engine

The engine is a static Go binary for linux/amd64. This section maps every
third-party Go module in the engine's build graph, plus the Go standard
library, to its version, license, and original license text.

Toolchain: Go 1.27.4, `CGO_ENABLED=0`, `GOOS=linux`, `GOARCH=amd64`.

| Component | Version | License | License files |
| --- | --- | --- | --- |
| Go standard library | 1.27.4 | BSD-3-Clause | [LICENSE](licenses/go/LICENSE) |
| `github.com/spf13/cobra` | 1.10.2 | Apache-2.0 | [LICENSE.txt](licenses/cobra/LICENSE.txt) |
| `github.com/spf13/pflag` | 1.0.9 | BSD-3-Clause | [LICENSE](licenses/pflag/LICENSE) |
| `github.com/inconshreveable/mousetrap` | 1.1.0 | Apache-2.0 | [LICENSE](licenses/mousetrap/LICENSE) |
| `golang.org/x/sys` | 0.27.0 | BSD-3-Clause | [LICENSE](licenses/x-sys/LICENSE) |

The Go linker includes only the packages the engine imports. The notices above
cover the modules those packages come from, including build-time-only modules
recorded in `recorder/go.sum`.

## Editor

The editor is the native Qt application under `editor/`.

| Component | License | License files |
| --- | --- | --- |
| Lucide icons | ISC; Feather-derived icons are MIT | [lucide.txt](licenses/lucide.txt) |
| Inter font | SIL OFL 1.1 | [inter.txt](licenses/inter.txt) |
| Rust crates | MIT OR Apache-2.0 | [rust-crates.txt](licenses/rust-crates.txt) |
| `cxx-qt` and `cxx-qt-lib` | MIT OR Apache-2.0 | [cxx-qt-cmake-MIT.txt](licenses/cxx-qt-cmake-MIT.txt), [cxx-qt-cmake-Apache-2.0.txt](licenses/cxx-qt-cmake-Apache-2.0.txt) |

Rust crate versions are locked in `editor/Cargo.lock`.
