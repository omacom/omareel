//! A custom recordings folder in the panel's settings is where the editor
//! lists takes from and exports to. The panel writes `outputDir`; the editor
//! must resolve it exactly as the recorder does.

use reel_core::compat::qdir;
use reel_core::compat::qstandardpaths::{self, Location};
use reel_core::omarchy_paths;
use std::ffi::OsString;
use std::path::{Path, PathBuf};
use std::sync::{Mutex, MutexGuard, PoisonError};

static ENVIRONMENT: Mutex<()> = Mutex::new(());

struct Config {
    root: PathBuf,
    config_home: Option<OsString>,
    recents: Option<OsString>,
    _lock: MutexGuard<'static, ()>,
}

impl Config {
    fn new(name: &str) -> Config {
        let lock = ENVIRONMENT.lock().unwrap_or_else(PoisonError::into_inner);
        let root = std::env::temp_dir().join(format!("reel-recordings-{name}-{}", std::process::id()));
        let _ = std::fs::remove_dir_all(&root);
        std::fs::create_dir_all(root.join("omarchy")).unwrap();
        let config_home = std::env::var_os("XDG_CONFIG_HOME");
        let recents = std::env::var_os("REEL_RECENTS_DIR");
        // SAFETY: the lock keeps this binary's other tests out; nothing else here reads the
        // environment meanwhile.
        unsafe {
            std::env::set_var("XDG_CONFIG_HOME", &root);
            std::env::remove_var("REEL_RECENTS_DIR");
        }
        Config { root, config_home, recents, _lock: lock }
    }

    fn set_output_dir(&self, value: &str) {
        let body = format!("{{\"outputDir\":\"{value}\"}}");
        std::fs::write(self.root.join("omarchy/reel.json"), body).unwrap();
    }

    fn set_recents(&self, value: Option<&str>) {
        // SAFETY: as in new; the lock is still held.
        unsafe {
            match value {
                Some(path) => std::env::set_var("REEL_RECENTS_DIR", path),
                None => std::env::remove_var("REEL_RECENTS_DIR"),
            }
        }
    }
}

impl Drop for Config {
    fn drop(&mut self) {
        // SAFETY: as in new; the lock is still held.
        unsafe {
            match self.config_home.take() {
                Some(value) => std::env::set_var("XDG_CONFIG_HOME", value),
                None => std::env::remove_var("XDG_CONFIG_HOME"),
            }
            match self.recents.take() {
                Some(value) => std::env::set_var("REEL_RECENTS_DIR", value),
                None => std::env::remove_var("REEL_RECENTS_DIR"),
            }
        }
        let _ = std::fs::remove_dir_all(&self.root);
    }
}

fn default_directory() -> String {
    qdir::file_path(&qstandardpaths::writable_location(Location::Movies), "reel")
}

#[test]
fn a_configured_folder_is_the_editors_recordings_directory() {
    let config = Config::new("absolute");
    let clips = config.root.join("Clips");
    config.set_output_dir(clips.to_str().unwrap());
    assert_eq!(omarchy_paths::recordings_directory(), clips.to_string_lossy());
}

#[test]
fn a_home_relative_folder_expands() {
    let config = Config::new("home");
    config.set_output_dir("~/Videos/Clips");
    assert_eq!(omarchy_paths::recordings_directory(), qdir::file_path(&qdir::home_path(), "Videos/Clips"));
}

#[test]
fn no_setting_keeps_the_default_folder() {
    let config = Config::new("default");
    config.set_output_dir("");
    assert_eq!(omarchy_paths::recordings_directory(), default_directory());
    std::fs::remove_file(Path::new(&config.root.join("omarchy/reel.json"))).unwrap();
    assert_eq!(omarchy_paths::recordings_directory(), default_directory());
}

#[test]
fn the_development_override_wins_but_empty_falls_through() {
    let config = Config::new("override");
    config.set_output_dir("/srv/configured");
    config.set_recents(Some("/srv/recents"));
    assert_eq!(omarchy_paths::recordings_directory(), "/srv/recents");
    config.set_recents(Some(""));
    assert_eq!(omarchy_paths::recordings_directory(), "/srv/configured");
}
