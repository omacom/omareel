//! Merging the pre-merge default recordings folders into Reel's default folder.
//!
//! The recorder's Go engine does the full migration (`recorder/internal/migrate.OutputFolder`)
//! whenever it runs. The editor can be launched on its own after an upgrade, though, so it
//! performs the same folder merge before it shows or exports to the recordings folder.

use crate::compat::{qdir, qstandardpaths};
use crate::omarchy_paths;
use crate::shared_settings;
use std::path::Path;

const LEGACY_FOLDERS: [&str; 3] = ["Reel", "omareel", "omarecord"];

/// Moves or merges the legacy default recordings folders into `~/Videos/reel`.
///
/// A custom `outputDir` is never touched. Conflicts are left in the old folder rather than
/// overwritten, and a stored `outputDir` that only named a legacy default is cleared so the
/// editor follows the default folder again.
pub fn merge_legacy_recordings() {
    let videos = qstandardpaths::writable_location(qstandardpaths::Location::Movies);
    let current = qdir::file_path(&videos, "reel");
    for name in LEGACY_FOLDERS {
        let legacy = qdir::file_path(&videos, name);
        let configured = shared_settings::output_dir();
        if !configured.is_empty() && omarchy_paths::expand_home(&configured) != legacy {
            continue;
        }
        if !qdir::FileInfo::new(legacy.clone()).is_dir() {
            continue;
        }
        if same_directory(&legacy, &current) {
            let _ = shared_settings::clear_output_dir();
            continue;
        }
        if merge_folder(&legacy, &current) && !configured.is_empty() {
            let _ = shared_settings::clear_output_dir();
        }
    }
}

fn same_directory(left: &str, right: &str) -> bool {
    match (std::fs::canonicalize(left), std::fs::canonicalize(right)) {
        (Ok(left), Ok(right)) => left == right,
        _ => false,
    }
}

fn merge_folder(legacy: &str, current: &str) -> bool {
    let source = Path::new(legacy);
    let target = Path::new(current);
    if !source.is_dir() {
        return false;
    }
    if !target.exists() {
        return std::fs::rename(source, target).is_ok();
    }
    if !target.is_dir() {
        return false;
    }
    merge_into(source, target)
}

fn merge_into(source: &Path, target: &Path) -> bool {
    let Ok(entries) = std::fs::read_dir(source) else {
        return false;
    };
    let mut moved = false;
    for entry in entries.flatten() {
        let from = entry.path();
        let to = target.join(entry.file_name());
        let Ok(kind) = entry.file_type() else {
            continue;
        };
        if std::fs::symlink_metadata(&to).is_err() {
            if std::fs::rename(&from, &to).is_ok() {
                moved = true;
            }
            continue;
        }
        // Never follow a symlinked directory while merging: the move must stay inside the
        // recordings folder.
        if kind.is_dir() {
            if let Ok(meta) = std::fs::symlink_metadata(&to) {
                if meta.file_type().is_dir() {
                    moved |= merge_into(&from, &to);
                    let _ = std::fs::remove_dir(&from);
                }
            }
        }
    }
    let _ = std::fs::remove_dir(source);
    moved
}
