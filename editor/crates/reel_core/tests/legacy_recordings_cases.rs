//! `legacy_recordings::merge_legacy_recordings`: the editor's standalone first-use
//! migration of the pre-merge default recordings folders.

use reel_core::compat::qjson;
use reel_core::legacy_recordings::{merge_legacy_recordings, resolve_recordings_path};
use std::ffi::OsString;
use std::path::{Path, PathBuf};
use std::sync::{Mutex, MutexGuard, PoisonError};

static ENVIRONMENT: Mutex<()> = Mutex::new(());

struct Env {
    root: PathBuf,
    previous: Vec<(&'static str, Option<OsString>)>,
    _lock: MutexGuard<'static, ()>,
}

impl Env {
    fn new(name: &str) -> Env {
        let lock = ENVIRONMENT.lock().unwrap_or_else(PoisonError::into_inner);
        let root = std::env::temp_dir().join(format!("reel-legacy-recordings-{name}-{}", std::process::id()));
        let _ = std::fs::remove_dir_all(&root);
        std::fs::create_dir_all(root.join("home")).unwrap();
        std::fs::create_dir_all(root.join("config")).unwrap();
        let previous = [
            "HOME",
            "XDG_CONFIG_HOME",
            "XDG_RUNTIME_DIR",
            "XDG_STATE_HOME",
            "XDG_VIDEOS_DIR",
            "REEL_RECENTS_DIR",
        ]
        .into_iter()
        .map(|name| (name, std::env::var_os(name)))
        .collect();
        std::fs::create_dir_all(root.join("runtime")).unwrap();
        std::fs::create_dir_all(root.join("state")).unwrap();
        // SAFETY: the lock keeps this binary's other tests out; nothing else here reads the
        // environment meanwhile.
        unsafe {
            std::env::set_var("HOME", root.join("home"));
            std::env::set_var("XDG_CONFIG_HOME", root.join("config"));
            std::env::set_var("XDG_RUNTIME_DIR", root.join("runtime"));
            std::env::set_var("XDG_STATE_HOME", root.join("state"));
            std::env::remove_var("XDG_VIDEOS_DIR");
            std::env::remove_var("REEL_RECENTS_DIR");
        }
        Env { root, previous, _lock: lock }
    }

    fn home(&self) -> PathBuf {
        self.root.join("home")
    }

    fn videos(&self) -> PathBuf {
        self.home().join("Videos")
    }

    fn current(&self) -> PathBuf {
        self.videos().join("reel")
    }

    fn legacy(&self, name: &str) -> PathBuf {
        self.videos().join(name)
    }

    fn runtime(&self) -> PathBuf {
        self.root.join("runtime/reel")
    }

    fn write_settings(&self, body: &str) {
        let dir = self.root.join("config/omarchy");
        std::fs::create_dir_all(&dir).unwrap();
        std::fs::write(dir.join("reel.json"), body).unwrap();
    }

    fn read_settings(&self) -> qjson::Object {
        let body = std::fs::read(self.root.join("config/omarchy/reel.json")).unwrap();
        qjson::from_json(&body).unwrap().to_object()
    }
}

impl Drop for Env {
    fn drop(&mut self) {
        // SAFETY: as in new; the lock is still held.
        unsafe {
            for (name, value) in self.previous.drain(..) {
                match value {
                    Some(value) => std::env::set_var(name, value),
                    None => std::env::remove_var(name),
                }
            }
        }
        let _ = std::fs::remove_dir_all(&self.root);
    }
}

fn write(path: &Path, body: &str) {
    std::fs::create_dir_all(path.parent().unwrap()).unwrap();
    std::fs::write(path, body).unwrap();
}

#[test]
fn legacy_folders_move_into_the_default_folder() {
    let env = Env::new("move");
    write(&env.legacy("omareel/Take.omareel/screen.mp4"), "take");
    write(&env.legacy("omarecord/older.mp4"), "older");
    write(&env.legacy("Reel/renamed.mp4"), "reel");

    merge_legacy_recordings();

    assert!(env.current().join("Take.omareel/screen.mp4").is_file());
    assert!(env.current().join("older.mp4").is_file());
    assert!(env.current().join("renamed.mp4").is_file());
    assert!(!env.legacy("omareel").exists());
    assert!(!env.legacy("omarecord").exists());
    assert!(!env.legacy("Reel").exists());
}

#[test]
fn an_active_recording_keeps_the_legacy_folder_in_place() {
    let live_pid = std::process::id();
    for status in ["starting", "recording", "paused", "finalizing"] {
        let env = Env::new(&format!("busy-{status}"));
        write(&env.legacy("omareel/Take.omareel/screen.mp4"), "screen");
        let body = match status {
            "starting" => {
                write(&env.runtime().join("starting"), &live_pid.to_string());
                r#"{"status":"starting"}"#.to_string()
            }
            "recording" | "paused" => format!(
                r#"{{"status":"{status}","ownerPid":{live_pid},"pid":{live_pid}}}"#,
            ),
            _ => format!(r#"{{"status":"finalizing","finalizePid":{live_pid}}}"#),
        };
        write(&env.runtime().join("state.json"), &body);

        merge_legacy_recordings();

        assert!(
            env.legacy("omareel/Take.omareel/screen.mp4").is_file(),
            "{status} moved the live folder"
        );
        assert!(!env.current().exists(), "{status} created a new recordings folder");
    }
}

#[test]
fn stale_take_states_do_not_block_migration() {
    const DEAD_PID: i64 = 1 << 30;
    for status in ["starting", "recording", "paused", "finalizing"] {
        let env = Env::new(&format!("stale-{status}"));
        write(&env.legacy("omareel/Take.omareel/screen.mp4"), "screen");
        let body = match status {
            "starting" => {
                write(&env.runtime().join("starting"), &DEAD_PID.to_string());
                r#"{"status":"starting","ownerPid":1073741824,"pid":1073741824}"#.to_string()
            }
            "recording" | "paused" => format!(
                r#"{{"status":"{status}","ownerPid":{DEAD_PID},"pid":{DEAD_PID}}}"#,
            ),
            _ => format!(
                r#"{{"status":"finalizing","ownerPid":{DEAD_PID},"pid":{DEAD_PID},"finalizePid":{DEAD_PID},"finalizeAt":1}}"#,
            ),
        };
        write(&env.runtime().join("state.json"), &body);

        merge_legacy_recordings();

        assert!(
            env.current().join("Take.omareel/screen.mp4").is_file(),
            "{status} stale state blocked migration"
        );
        assert!(!env.legacy("omareel").exists());
    }
}

#[test]
fn a_running_save_job_keeps_the_legacy_folder_in_place() {
    let env = Env::new("busy-save");
    write(&env.legacy("Reel/Take.reel/screen.mp4"), "screen");
    write(
        &env.runtime().join("saves/job.json"),
        &format!(
            r#"{{"id":"job","file":"/tmp/Take.reel","pid":{},"createdAt":1}}"#,
            std::process::id()
        ),
    );

    merge_legacy_recordings();

    assert!(env.legacy("Reel/Take.reel/screen.mp4").is_file());
    assert!(!env.current().exists());
}

#[test]
fn a_newly_started_save_job_keeps_the_legacy_folder_in_place() {
    let env = Env::new("busy-save-grace");
    write(&env.legacy("Reel/Take.reel/screen.mp4"), "screen");
    let now = std::time::SystemTime::now()
        .duration_since(std::time::UNIX_EPOCH)
        .unwrap()
        .as_secs();
    write(
        &env.runtime().join("saves/job.json"),
        &format!(r#"{{"id":"job","file":"/tmp/Take.reel","createdAt":{now}}}"#),
    );

    merge_legacy_recordings();

    assert!(env.legacy("Reel/Take.reel/screen.mp4").is_file());
    assert!(!env.current().exists());
}

#[test]
fn stale_save_jobs_do_not_block_migration() {
    let env = Env::new("stale-jobs");
    write(&env.legacy("Reel/Take.reel/screen.mp4"), "screen");
    write(
        &env.runtime().join("saves/dead.json"),
        r#"{"id":"dead","pid":1073741824,"createdAt":1}"#,
    );
    write(&env.runtime().join("saves/old.json"), r#"{"id":"old","createdAt":1}"#);
    write(&env.runtime().join("saves/empty.json"), r#"{"id":"empty"}"#);

    merge_legacy_recordings();

    assert!(env.current().join("Take.reel/screen.mp4").is_file());
    assert!(!env.legacy("Reel").exists());
}

#[test]
fn a_held_recorder_lock_keeps_the_legacy_folder_in_place() {
    use std::os::unix::io::AsRawFd;

    let env = Env::new("locked");
    write(&env.legacy("omareel/Take.omareel/screen.mp4"), "screen");
    std::fs::create_dir_all(env.runtime()).unwrap();
    let file = std::fs::OpenOptions::new()
        .create(true)
        .read(true)
        .write(true)
        .open(env.runtime().join("lock"))
        .unwrap();
    // SAFETY: the descriptor is open; flock takes no pointers.
    assert_eq!(unsafe { libc::flock(file.as_raw_fd(), libc::LOCK_EX | libc::LOCK_NB) }, 0);

    merge_legacy_recordings();

    assert!(env.legacy("omareel/Take.omareel/screen.mp4").is_file());
    assert!(!env.current().exists());
    // SAFETY: the descriptor is open; flock takes no pointers.
    unsafe { libc::flock(file.as_raw_fd(), libc::LOCK_UN) };
    merge_legacy_recordings();
    assert!(env.current().join("Take.omareel/screen.mp4").is_file());
    assert!(!env.legacy("omareel").exists());
}

#[test]
fn merging_never_overwrites_a_conflict() {
    let env = Env::new("conflict");
    write(&env.current().join("keep.mp4"), "new-keep");
    write(&env.current().join("dup.mp4"), "new-dup");
    write(&env.legacy("omareel/move.mp4"), "old-move");
    write(&env.legacy("omareel/dup.mp4"), "old-dup");
    write(&env.legacy("omareel/nested/Take.reel/screen.mp4"), "nested");

    merge_legacy_recordings();

    assert_eq!(std::fs::read_to_string(env.current().join("keep.mp4")).unwrap(), "new-keep");
    assert_eq!(std::fs::read_to_string(env.current().join("dup.mp4")).unwrap(), "new-dup");
    assert_eq!(std::fs::read_to_string(env.current().join("move.mp4")).unwrap(), "old-move");
    assert!(env.current().join("nested/Take.reel/screen.mp4").is_file());
    assert_eq!(std::fs::read_to_string(env.legacy("omareel/dup.mp4")).unwrap(), "old-dup");
    assert!(!env.legacy("omareel/move.mp4").exists());
}

#[test]
fn a_custom_recordings_folder_leaves_the_legacy_folders_alone() {
    let env = Env::new("custom");
    env.write_settings(r#"{"outputDir":"/srv/my-takes"}"#);
    write(&env.legacy("omareel/old.mp4"), "old");

    merge_legacy_recordings();

    assert!(env.legacy("omareel/old.mp4").is_file());
    assert!(!env.current().exists());
}

#[test]
fn a_stored_legacy_output_folder_follows_the_default_again() {
    let env = Env::new("configured");
    let legacy = env.legacy("omareel");
    let body = format!(
        r#"{{"outputDir":"{}","fps":30,"extra":"keep"}}"#,
        legacy.to_str().unwrap().replace('\\', "\\\\")
    );
    env.write_settings(&body);
    write(&legacy.join("old.mp4"), "old");

    merge_legacy_recordings();

    assert!(env.current().join("old.mp4").is_file());
    assert!(!legacy.exists());
    let settings = env.read_settings();
    assert_eq!(settings.value("outputDir").to_string_or("x"), "");
    assert!(settings.value("shellSettingsMigrated").to_bool(false));
    assert_eq!(settings.value("fps").to_int(0), 30);
    assert_eq!(settings.value("extra").to_string_or("x"), "keep");
}

#[test]
fn a_home_relative_legacy_output_folder_is_recognized() {
    let env = Env::new("home-relative");
    env.write_settings(r#"{"outputDir":"~/Videos/omarecord"}"#);
    write(&env.legacy("omarecord/old.mp4"), "old");

    merge_legacy_recordings();

    assert!(env.current().join("old.mp4").is_file());
    assert_eq!(env.read_settings().value("outputDir").to_string_or("x"), "");
}

#[test]
fn a_legacy_settings_output_folder_is_cleared_when_reel_json_is_new() {
    let env = Env::new("legacy-settings");
    let legacy_dir = env.root.join("config/omareel");
    std::fs::create_dir_all(&legacy_dir).unwrap();
    std::fs::write(
        legacy_dir.join("settings.json"),
        format!(r#"{{"outputDir":"~/Videos/omareel","systemAudio":true}}"#),
    )
    .unwrap();
    write(&env.legacy("omareel/Old.omareel/screen.mp4"), "screen");

    merge_legacy_recordings();

    assert!(env.current().join("Old.omareel/screen.mp4").is_file());
    assert!(!env.legacy("omareel").exists());
    let settings = env.read_settings();
    assert_eq!(settings.value("outputDir").to_string_or("x"), "");
}

#[test]
fn a_moved_bundle_path_resolves_to_the_new_folder() {
    let env = Env::new("resolve-moved");
    write(&env.legacy("omareel/Take.omareel/screen.mp4"), "take");
    let old = env.legacy("omareel/Take.omareel");

    merge_legacy_recordings();

    let resolved = resolve_recordings_path(old.to_str().unwrap());
    assert_eq!(Path::new(&resolved), env.current().join("Take.omareel"));
}

#[test]
fn an_existing_bundle_path_is_kept() {
    let env = Env::new("resolve-existing");
    let bundle = env.current().join("Take.omareel");
    write(&bundle.join("screen.mp4"), "take");

    assert_eq!(Path::new(&resolve_recordings_path(bundle.to_str().unwrap())), bundle);
}

#[test]
fn a_missing_path_without_a_moved_copy_is_kept() {
    let env = Env::new("resolve-missing");
    write(&env.legacy("omareel/Take.omareel/screen.mp4"), "take");

    merge_legacy_recordings();

    let missing = env.current().join("Missing.reel");
    assert_eq!(Path::new(&resolve_recordings_path(missing.to_str().unwrap())), missing);
    let legacy_missing = env.legacy("omareel/Missing.reel");
    assert_eq!(Path::new(&resolve_recordings_path(legacy_missing.to_str().unwrap())), legacy_missing);
}

#[test]
fn a_conflicting_legacy_bundle_still_resolves_to_the_old_path() {
    let env = Env::new("resolve-conflict");
    write(&env.legacy("omareel/Take.omareel/screen.mp4"), "old-take");
    write(&env.current().join("Take.omareel/screen.mp4"), "new-take");
    let old = env.legacy("omareel/Take.omareel");

    merge_legacy_recordings();

    assert_eq!(Path::new(&resolve_recordings_path(old.to_str().unwrap())), old);
    assert_eq!(std::fs::read_to_string(old.join("screen.mp4")).unwrap(), "old-take");
}

#[test]
fn a_colliding_bundle_is_left_whole_in_the_old_folder() {
    let env = Env::new("bundle-collision");
    write(&env.legacy("omareel/Take.reel/screen.mp4"), "old-screen");
    write(&env.legacy("omareel/Take.reel/project.json"), "old-project");
    write(&env.legacy("omareel/Take.reel/camera.mp4"), "old-camera");
    write(&env.legacy("omareel/Unique.reel/screen.mp4"), "unique-screen");
    write(&env.current().join("Take.reel/screen.mp4"), "new-screen");
    write(&env.current().join("Take.reel/project.json"), "new-project");

    merge_legacy_recordings();

    assert_eq!(std::fs::read_to_string(env.current().join("Take.reel/screen.mp4")).unwrap(), "new-screen");
    assert_eq!(std::fs::read_to_string(env.current().join("Take.reel/project.json")).unwrap(), "new-project");
    assert!(!env.current().join("Take.reel/camera.mp4").exists());
    assert_eq!(std::fs::read_to_string(env.legacy("omareel/Take.reel/screen.mp4")).unwrap(), "old-screen");
    assert_eq!(std::fs::read_to_string(env.legacy("omareel/Take.reel/project.json")).unwrap(), "old-project");
    assert_eq!(std::fs::read_to_string(env.legacy("omareel/Take.reel/camera.mp4")).unwrap(), "old-camera");
    assert_eq!(std::fs::read_to_string(env.current().join("Unique.reel/screen.mp4")).unwrap(), "unique-screen");
    assert!(!env.legacy("omareel/Unique.reel").exists());
}
