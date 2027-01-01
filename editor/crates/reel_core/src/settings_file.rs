//! The recorder's settings file, `$XDG_CONFIG_HOME/omarchy/reel.json`.
//!
//! The panel's Go engine writes this file and the editor writes it too. Both
//! take the same advisory lock (`reel.json.lock`) around a read-modify-write,
//! so a cursor change made in the editor cannot drop a capture setting the
//! panel saved at the same moment. The lock is released when the guard drops.

use crate::compat::qdir::{self, FileInfo};
use crate::compat::qfile;
use crate::compat::qjson::{self, Format, Object, Value};
use crate::compat::qsavefile;
use crate::compat::qstandardpaths::{self, Location};
use std::os::unix::io::AsRawFd;

/// `$XDG_CONFIG_HOME/omarchy/reel.json`.
pub fn path() -> String {
    let config = qstandardpaths::writable_location(Location::Config);
    qdir::file_path(&config, "omarchy/reel.json")
}

/// The lock both applications take around a read-modify-write.
pub fn lock_path() -> String {
    path() + ".lock"
}

/// Holds the settings lock until dropped.
pub struct Guard {
    file: std::fs::File,
}

impl Drop for Guard {
    fn drop(&mut self) {
        // SAFETY: the fd is valid for the life of `file`; flock takes no pointers.
        unsafe { libc::flock(self.file.as_raw_fd(), libc::LOCK_UN) };
    }
}

/// Takes the settings lock, blocking while the other application writes. A
/// missing lock file or a filesystem that refuses it is not fatal: the update
/// still runs, it just cannot be serialized.
pub fn lock() -> Option<Guard> {
    let path = lock_path();
    if !qdir::mkpath(&FileInfo::new(path.clone()).absolute_path()) {
        return None;
    }
    let file = std::fs::OpenOptions::new().create(true).read(true).write(true).open(path).ok()?;
    // SAFETY: as in Drop.
    if unsafe { libc::flock(file.as_raw_fd(), libc::LOCK_EX) } == 0 {
        return Some(Guard { file });
    }
    None
}

/// The settings document, or an empty object when it is missing or malformed.
pub fn read() -> Object {
    read_at(&path())
}

/// One JSON object from `path`, or an empty object.
pub fn read_at(path: &str) -> Object {
    let Ok(bytes) = qfile::read_all(path) else {
        return Object::new();
    };
    match qjson::from_json(&bytes) {
        Ok(Value::Object(object)) => object,
        _ => Object::new(),
    }
}

/// Runs `changed` over the current document under the lock and saves it. Every
/// key the caller does not touch is preserved.
pub fn update(changed: impl FnOnce(&mut Object)) -> Result<(), String> {
    let _guard = lock();
    let path = path();
    if !qdir::mkpath(&FileInfo::new(path.clone()).absolute_path()) {
        return Err("Could not create the settings directory".into());
    }
    let mut root = read_at(&path);
    changed(&mut root);
    qsavefile::save(&path, Value::Object(root).to_json(Format::Indented).as_bytes())
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn both_writers_use_one_path() {
        assert_eq!(crate::shared_settings::settings_path(), path());
        assert_eq!(crate::shared_style::settings_path(), path());
        assert_eq!(lock_path(), path() + ".lock");
    }
}
