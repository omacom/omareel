//! Merging the pre-merge default recordings folders into Reel's default folder.
//!
//! The recorder's Go engine does the full migration (`recorder/internal/migrate.OutputFolder`)
//! whenever it runs. The editor can be launched on its own after an upgrade, though, so it
//! performs the same folder merge before it shows or exports to the recordings folder.

use crate::compat::qjson::Value;
use crate::compat::{qdir, qfile, qjson, qstandardpaths};
use crate::omarchy_paths;
use crate::shared_settings;
use std::os::unix::fs::PermissionsExt;
use std::os::unix::io::AsRawFd;
use std::path::Path;

const LEGACY_FOLDERS: [&str; 3] = ["Reel", "omareel", "omarecord"];
const MAX_STATE_BYTES: u64 = 256 * 1024;
const MAX_JOB_BYTES: u64 = 64 * 1024;
// Matches the Go recorder's startup grace for state and save processes.
const STARTUP_GRACE_SECS: i64 = 20;

/// Moves or merges the legacy default recordings folders into `~/Videos/reel`.
///
/// A custom `outputDir` is never touched. Conflicts are left in the old folder rather than
/// overwritten, and a stored `outputDir` that only named a legacy default is cleared so the
/// editor follows the default folder again.
pub fn merge_legacy_recordings() {
    let videos = qstandardpaths::writable_location(qstandardpaths::Location::Movies);
    let current = qdir::file_path(&videos, "reel");
    // Hold the recorder's runtime lock until every folder is merged, and leave
    // a busy recorder's live folders alone: moving a take out from under an
    // encoder breaks the path the save pass will look up.
    let mut _lock: Option<RecorderLock> = None;
    for name in LEGACY_FOLDERS {
        let legacy = qdir::file_path(&videos, name);
        let configured = shared_settings::output_dir();
        if !configured.is_empty() && omarchy_paths::expand_home(&configured) != legacy {
            continue;
        }
        if !qdir::FileInfo::new(legacy.clone()).is_dir() {
            continue;
        }
        if _lock.is_none() {
            let runtime = recorder_runtime_dir();
            let Some(lock) = try_lock_recorder(&runtime) else {
                return;
            };
            if recorder_busy(&runtime) {
                return;
            }
            _lock = Some(lock);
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

/// Holds the recorder's runtime lock until dropped, matching
/// `platform.TryAcquire` in the Go engine.
struct RecorderLock {
    file: std::fs::File,
}

impl Drop for RecorderLock {
    fn drop(&mut self) {
        // SAFETY: the descriptor is open; flock takes no pointers.
        unsafe { libc::flock(self.file.as_raw_fd(), libc::LOCK_UN) };
    }
}

/// The Go engine's runtime folder (`platform.Discover`): `$XDG_RUNTIME_DIR/reel`
/// when the runtime directory exists, else `$XDG_STATE_HOME/omarchy/reel/run`.
fn recorder_runtime_dir() -> String {
    let runtime_root = qdir::env_var("XDG_RUNTIME_DIR").unwrap_or_default();
    if !runtime_root.is_empty() && qdir::dir_exists(&runtime_root) {
        return qdir::file_path(&runtime_root, "reel");
    }
    let home = qdir::env_var("HOME")
        .filter(|home| !home.is_empty())
        .unwrap_or_else(|| "/tmp".into());
    let state_home = qdir::env_var("XDG_STATE_HOME")
        .filter(|state| !state.is_empty())
        .unwrap_or_else(|| qdir::file_path(&home, ".local/state"));
    qdir::file_path(&state_home, "omarchy/reel/run")
}

fn try_lock_recorder(runtime: &str) -> Option<RecorderLock> {
    if !qdir::mkpath(runtime) {
        return None;
    }
    let _ = std::fs::set_permissions(runtime, std::fs::Permissions::from_mode(0o700));
    let file = std::fs::OpenOptions::new()
        .create(true)
        .read(true)
        .write(true)
        .open(qdir::file_path(runtime, "lock"))
        .ok()?;
    // SAFETY: the descriptor is open; flock takes no pointers.
    if unsafe { libc::flock(file.as_raw_fd(), libc::LOCK_EX | libc::LOCK_NB) } != 0 {
        return None;
    }
    Some(RecorderLock { file })
}

/// The Go engine's `migrate.busy`: an active take state or any live save job
/// means the recordings folder must not move. Records left behind by a crashed
/// recorder or save pass do not block it forever.
fn recorder_busy(runtime: &str) -> bool {
    recorder_state_active(runtime) || recorder_has_jobs(runtime)
}

fn recorder_state_active(runtime: &str) -> bool {
    let path = qdir::file_path(runtime, "state.json");
    let Ok(meta) = std::fs::metadata(&path) else {
        return false;
    };
    if !meta.is_file() || meta.len() > MAX_STATE_BYTES {
        return false;
    }
    let Ok(bytes) = qfile::read_all(&path) else {
        return false;
    };
    let Ok(Value::Object(state)) = qjson::from_json(&bytes) else {
        return false;
    };
    let pid = |key: &str| state.value(key).to_integer(0);
    let owner_alive = || pid_alive(pid("ownerPid"));
    let encoder_alive = || pid_alive(pid("pid"));
    match state.value("status").as_str().unwrap_or("") {
        "starting" => {
            let starting = read_pid(&qdir::file_path(runtime, "starting"));
            owner_alive() || encoder_alive() || pid_alive(starting)
        }
        "recording" | "paused" => owner_alive() || encoder_alive(),
        "finalizing" => {
            let finalize_pid = pid("finalizePid");
            if owner_alive() || encoder_alive() || pid_alive(finalize_pid) {
                return true;
            }
            let finalize_at = pid("finalizeAt");
            finalize_pid <= 0 && finalize_at > 0 && now_secs() - finalize_at < STARTUP_GRACE_SECS
        }
        _ => false,
    }
}

fn recorder_has_jobs(runtime: &str) -> bool {
    let saves = qdir::file_path(runtime, "saves");
    let Ok(entries) = std::fs::read_dir(&saves) else {
        return false;
    };
    for entry in entries.flatten() {
        let path = entry.path();
        let Some(name) = path.file_name().and_then(|name| name.to_str()) else {
            continue;
        };
        if !name.ends_with(".json") {
            continue;
        }
        let Ok(meta) = entry.metadata() else {
            continue;
        };
        if !meta.is_file() || meta.len() > MAX_JOB_BYTES {
            continue;
        }
        let Ok(bytes) = std::fs::read(&path) else {
            continue;
        };
        let Ok(Value::Object(job)) = qjson::from_json(&bytes) else {
            continue;
        };
        let pid = job.value("pid").to_integer(0);
        if pid > 0 {
            if pid_alive(pid) {
                return true;
            }
            continue;
        }
        let created = job.value("createdAt").to_integer(0);
        if created > 0 && now_secs() - created < STARTUP_GRACE_SECS {
            return true;
        }
    }
    false
}

fn read_pid(path: &str) -> i64 {
    let Ok(bytes) = qfile::read_all(path) else {
        return 0;
    };
    String::from_utf8_lossy(&bytes).trim().parse().unwrap_or(0)
}

fn pid_alive(pid: i64) -> bool {
    if pid <= 0 || pid > i64::from(i32::MAX) {
        return false;
    }
    // SAFETY: signal 0 only checks whether the process exists.
    if unsafe { libc::kill(pid as libc::pid_t, 0) } == 0 {
        return true;
    }
    std::io::Error::last_os_error().raw_os_error() == Some(libc::EPERM)
}

fn now_secs() -> i64 {
    std::time::SystemTime::now()
        .duration_since(std::time::UNIX_EPOCH)
        .map(|elapsed| elapsed.as_secs() as i64)
        .unwrap_or(0)
}

/// Resolves a bundle path named after migration moved its legacy folder. The
/// result is always absolute; an existing path, a path outside the migrated
/// folders, or a path whose moved location is missing is returned as given.
pub fn resolve_recordings_path(path: &str) -> String {
    let absolute = qdir::absolute_path(path);
    if Path::new(&absolute).exists() {
        return absolute;
    }
    let videos = qstandardpaths::writable_location(qstandardpaths::Location::Movies);
    let current = qdir::file_path(&videos, "reel");
    let configured = shared_settings::output_dir();
    for name in LEGACY_FOLDERS {
        let legacy = qdir::file_path(&videos, name);
        if !configured.is_empty() && omarchy_paths::expand_home(&configured) != legacy {
            continue;
        }
        let Ok(relative) = Path::new(&absolute).strip_prefix(Path::new(&legacy)) else {
            continue;
        };
        if relative.as_os_str().is_empty() {
            continue;
        }
        let candidate = Path::new(&current).join(relative);
        if candidate.exists() {
            return candidate.to_string_lossy().into_owned();
        }
    }
    absolute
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

fn is_recording_bundle(path: &Path) -> bool {
    let Some(name) = path.file_name() else {
        return false;
    };
    let name = name.to_string_lossy();
    [".reel", ".omareel", ".omarecord"].iter().any(|suffix| name.ends_with(suffix))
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
            // Recording bundles are whole units. Leave a colliding old bundle
            // untouched instead of merging an old project or camera track into
            // a different screen capture.
            if is_recording_bundle(&from) {
                continue;
            }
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
