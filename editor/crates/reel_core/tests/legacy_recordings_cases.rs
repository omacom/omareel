//! `legacy_recordings::merge_legacy_recordings`: the editor's standalone first-use
//! migration of the pre-merge default recordings folders.

use reel_core::compat::qjson;
use reel_core::legacy_recordings::merge_legacy_recordings;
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
        let previous = ["HOME", "XDG_CONFIG_HOME", "XDG_VIDEOS_DIR", "REEL_RECENTS_DIR"]
            .into_iter()
            .map(|name| (name, std::env::var_os(name)))
            .collect();
        // SAFETY: the lock keeps this binary's other tests out; nothing else here reads the
        // environment meanwhile.
        unsafe {
            std::env::set_var("HOME", root.join("home"));
            std::env::set_var("XDG_CONFIG_HOME", root.join("config"));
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
