//! The recordings folder shared by the panel and the editor.
//!
//! The recorder keeps its settings in `$XDG_CONFIG_HOME/omarchy/reel.json`. The editor reads
//! `outputDir` from the same file, falling back to the legacy `settings.json` files from before
//! the recorder and editor were merged. Everything else in the settings document belongs to
//! the panel and is left untouched here.

use crate::compat::qjson::{Object, Value};
use crate::compat::{qdir, qstandardpaths};

/// `$XDG_CONFIG_HOME/omarchy/reel.json`, the settings file the panel and editor share.
pub fn settings_path() -> String {
    crate::settings_file::path()
}

fn legacy_settings_path() -> String {
    qdir::file_path(&qstandardpaths::writable_location(qstandardpaths::Location::Config), "reel/settings.json")
}

fn omareel_legacy_settings_path() -> String {
    qdir::file_path(&qstandardpaths::writable_location(qstandardpaths::Location::Config), "omareel/settings.json")
}

fn older_legacy_settings_path() -> String {
    qdir::file_path(&qstandardpaths::writable_location(qstandardpaths::Location::Config), "omarecord/settings.json")
}

fn string_at(root: &Object, key: &str) -> Option<String> {
    let value = root.value(key);
    if value.is_undefined() || value.is_null() {
        return None;
    }
    Some(match value {
        Value::String(text) => text.clone(),
        Value::Bool(value) => value.to_string(),
        Value::Int(number) => number.to_string(),
        Value::Double(number) => number.to_string(),
        _ => return None,
    })
}

/// The configured recordings folder from `reel.json`, or the first existing legacy settings
/// file (`reel/settings.json`, then `omareel/settings.json`, then `omarecord/settings.json`).
/// An empty string means the default folder.
pub fn output_dir() -> String {
    let current = crate::settings_file::read();
    if let Some(value) = string_at(&current, "outputDir") {
        return value;
    }
    let legacy_path = [legacy_settings_path(), omareel_legacy_settings_path(), older_legacy_settings_path()]
        .into_iter()
        .find(|path| qdir::file_exists(path));
    let Some(path) = legacy_path else {
        return String::new();
    };
    let legacy = crate::settings_file::read_at(&path);
    string_at(&legacy, "outputDir").unwrap_or_default()
}

/// Clears a stored legacy recordings folder so the editor follows the default folder again.
/// The shell-settings marker keeps an older widget entry from restoring that folder later;
/// every other key in `reel.json` is preserved.
pub fn clear_output_dir() -> Result<(), String> {
    crate::settings_file::update(|root| {
        root.insert("outputDir", Value::from(""));
        root.insert("shellSettingsMigrated", Value::from(true));
    })
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn current_output_dir_wins_over_legacy() {
        let current = Object::from_iter([("outputDir", Value::from("/srv/current"))]);
        let legacy = Object::from_iter([("outputDir", Value::from("/srv/legacy"))]);
        assert_eq!(string_at(&current, "outputDir").unwrap(), "/srv/current");
        assert_eq!(string_at(&legacy, "outputDir").unwrap(), "/srv/legacy");
        let empty = Object::from_iter([("outputDir", Value::from(""))]);
        assert_eq!(string_at(&empty, "outputDir").as_deref(), Some(""));
    }
}
