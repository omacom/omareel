//! The cursor, keystroke, and export-quality defaults the panel and the editor
//! share.
//!
//! The recorder keeps its settings in `$XDG_CONFIG_HOME/omarchy/reel.json`. The
//! panel edits the same file through `reel config`, so a new bundle starts from
//! the cursor style the user picked there. When the editor changes one of those
//! values it writes the style block back, and the panel shows the result the
//! next time it opens.
//!
//! Capture settings (`fps`, `resolution`, `quality`) and the export frame rate or
//! size belong to the take, not this shared file: a small share export must not
//! lower what the next take captures.
//!
//! Only the editor's own defaults are read and written here. Every other key in
//! the recorder's file is kept as it is.

use crate::compat::qcolor::QColor;
use crate::compat::qjson::{Object, Value};
use crate::project::{Project, CURSOR_STYLES};

/// `$XDG_CONFIG_HOME/omarchy/reel.json`, the recorder's settings file.
pub fn settings_path() -> String {
    crate::settings_file::path()
}

fn root_object() -> Object {
    crate::settings_file::read()
}

fn bool_at(root: &Object, key: &str) -> Option<bool> {
    match root.value(key) {
        Value::Bool(value) => Some(*value),
        Value::Int(value) => Some(*value != 0),
        Value::Double(value) => Some(*value != 0.0),
        Value::String(text) => match text.trim().to_ascii_lowercase().as_str() {
            "1" | "true" | "yes" | "on" | "enabled" | "follow" => Some(true),
            "0" | "false" | "no" | "off" | "disabled" | "push" | "fixed" | "" => Some(false),
            _ => None,
        },
        _ => None,
    }
}

fn number_at(root: &Object, key: &str) -> Option<f64> {
    let value = root.value(key);
    if value.is_undefined() || value.is_null() {
        return None;
    }
    let number = value.to_double(f64::NAN);
    number.is_finite().then_some(number)
}

fn string_at(root: &Object, key: &str) -> Option<String> {
    let value = root.value(key);
    (!value.is_undefined() && !value.is_null()).then(|| value.to_string_or(""))
}

fn clamp(value: f64, low: f64, high: f64) -> f64 {
    value.max(low).min(high)
}

/// Applies the shared keys that are present to a new project. Missing keys leave
/// the editor's own default untouched, so an older settings file keeps working.
pub fn apply_json(root: &Object, project: &mut Project) {
    let cursor = &mut project.cursor;
    let keystrokes = &mut project.keystrokes;

    if let Some(value) = bool_at(root, "cursor") {
        cursor.visible = value;
    }
    if let Some(value) = number_at(root, "cursorSize") {
        cursor.size = clamp(value, 0.5, 3.0);
    }
    if let Some(value) = string_at(root, "cursorStyle") {
        if CURSOR_STYLES.contains(&value.as_str()) {
            cursor.style = value;
        }
    }
    if let Some(value) = bool_at(root, "cursorSmoothing") {
        cursor.smoothing = value;
    }
    if let Some(value) = number_at(root, "cursorSpringMass") {
        cursor.spring.mass = clamp(value, 0.2, 6.0);
    }
    if let Some(value) = number_at(root, "cursorSpringStiffness") {
        cursor.spring.stiffness = clamp(value, 50.0, 1000.0);
    }
    if let Some(value) = number_at(root, "cursorSpringDamping") {
        cursor.spring.damping = clamp(value, 5.0, 120.0);
    }
    if let Some(value) = number_at(root, "cursorClickShrink") {
        cursor.click_shrink = clamp(value, 0.0, 2.0);
    }
    if let Some(value) = number_at(root, "cursorHideIdleMs") {
        let ms = if value < 0.0 { -1 } else { value as i32 };
        let version = root.value("defaultsVersion").to_int(0);
        cursor.hide_when_idle_ms = if version < 3 && ms == 1500 { -1 } else { ms };
    }
    if let Some(value) = string_at(root, "cursorRingColor") {
        let color = QColor::parse(&value);
        if color.is_valid() {
            cursor.ring_color = color;
        }
    }
    if let Some(value) = string_at(root, "cursorClickSound") {
        cursor.click_sound = if value == "soft" { "soft" } else { "none" }.to_owned();
    }
    if let Some(value) = number_at(root, "cursorRotateOnXMovementRatio") {
        cursor.rotate_on_x_movement_ratio = clamp(value, 0.0, 2.0);
    }

    // Older configs kept the legacy shortcut switch under showShortcuts.
    if let Some(value) = bool_at(root, "keystrokesEnabled").or_else(|| bool_at(root, "showShortcuts")) {
        keystrokes.enabled = value;
    }
    if let Some(value) = string_at(root, "keystrokesPosition") {
        let shared =
            ["top-left", "top-center", "top-right", "bottom-left", "bottom-center", "bottom-right"];
        if shared.contains(&value.as_str()) {
            keystrokes.position = value;
        }
    }
    if let Some(value) = number_at(root, "keystrokesSize") {
        keystrokes.size = clamp(value, 0.5, 2.0);
    }
    if let Some(value) = number_at(root, "keystrokesHoldMs") {
        keystrokes.hold_ms = clamp(value, 100.0, 3000.0) as i32;
    }
}

/// The settings object with the project's cursor and keystroke values written
/// over `existing`, keeping every other key.
pub fn json_for(project: &Project, existing: &Object) -> Object {
    let mut root = existing.clone();
    let cursor = &project.cursor;
    let keystrokes = &project.keystrokes;
    let mut insert = |key: &str, value: Value| {
        root.insert(key, value);
    };

    insert("cursor", cursor.visible.into());
    insert("cursorSize", cursor.size.into());
    insert("cursorStyle", cursor.style.as_str().into());
    insert("cursorSmoothing", cursor.smoothing.into());
    insert("cursorSpringMass", cursor.spring.mass.into());
    insert("cursorSpringStiffness", cursor.spring.stiffness.into());
    insert("cursorSpringDamping", cursor.spring.damping.into());
    insert("cursorClickShrink", cursor.click_shrink.into());
    insert("cursorHideIdleMs", cursor.hide_when_idle_ms.into());
    insert("cursorRingColor", cursor.ring_color.name().into());
    insert("cursorClickSound", cursor.click_sound.as_str().into());
    insert("cursorRotateOnXMovementRatio", cursor.rotate_on_x_movement_ratio.into());

    insert("keystrokesEnabled", keystrokes.enabled.into());
    insert("keystrokesPosition", keystrokes.position.as_str().into());
    insert("keystrokesSize", keystrokes.size.into());
    insert("keystrokesHoldMs", keystrokes.hold_ms.into());
    root
}

/// Reads the shared settings and applies them to a project.
pub fn apply_to(project: &mut Project) {
    apply_json(&root_object(), project);
}

/// Every path [`save_paths`] understands.
pub const SHARED_PATHS: [&str; 17] = [
    "cursor.visible",
    "cursor.size",
    "cursor.style",
    "cursor.smoothing",
    "cursor.spring.mass",
    "cursor.spring.stiffness",
    "cursor.spring.damping",
    "cursor.clickShrink",
    "cursor.hideWhenIdleMs",
    "cursor.ringColor",
    "cursor.clickSound",
    "cursor.rotateOnXMovementRatio",
    "keystrokes.enabled",
    "keystrokes.position",
    "keystrokes.size",
    "keystrokes.holdMs",
    // Export quality is the editor's default for the next take; export frame
    // rate and size stay in the take's project so a share export cannot change
    // what the recorder captures next.
    "export.quality",
];

/// Writes only the values the user changed in the editor. A project keeps its
/// own cursor and keystroke choices, so changing one value must not push every
/// other value from that project onto the recorder's defaults.
pub fn save_paths(project: &Project, paths: &[String]) {
    let _ = crate::settings_file::update(|root| {
        for changed in paths {
            write_path(root, project, changed);
        }
    });
}

/// Writes the project's whole cursor and keystroke style back to the shared
/// settings, preserving the recorder's other keys.
pub fn save(project: &Project) {
    let paths: Vec<String> = SHARED_PATHS.iter().map(|path| (*path).to_owned()).collect();
    save_paths(project, &paths);
}

fn write_path(root: &mut Object, project: &Project, path: &str) {
    let cursor = &project.cursor;
    let keystrokes = &project.keystrokes;
    match path {
        "cursor.visible" => {
            root.insert("cursor", Value::from(cursor.visible));
        }
        "cursor.size" => {
            root.insert("cursorSize", Value::from(cursor.size));
        }
        "cursor.style" => {
            root.insert("cursorStyle", Value::from(cursor.style.as_str()));
        }
        "cursor.smoothing" => {
            root.insert("cursorSmoothing", Value::from(cursor.smoothing));
        }
        "cursor.spring.mass" => {
            root.insert("cursorSpringMass", Value::from(cursor.spring.mass));
        }
        "cursor.spring.stiffness" => {
            root.insert("cursorSpringStiffness", Value::from(cursor.spring.stiffness));
        }
        "cursor.spring.damping" => {
            root.insert("cursorSpringDamping", Value::from(cursor.spring.damping));
        }
        "cursor.clickShrink" => {
            root.insert("cursorClickShrink", Value::from(cursor.click_shrink));
        }
        "cursor.hideWhenIdleMs" => {
            root.insert("cursorHideIdleMs", Value::from(cursor.hide_when_idle_ms));
            // Keep in step with CurrentSettingsDefaultsVersion: choosing a hide
            // delay or Never here is a deliberate choice, not the old default.
            // Never lower a newer document back to version 3; later migrations
            // (such as openEditor at version 4) must still see their version.
            if root.value("defaultsVersion").to_int(0) < 3 {
                root.insert("defaultsVersion", Value::from(3));
            }
        }
        "cursor.ringColor" => {
            root.insert("cursorRingColor", Value::from(cursor.ring_color.name()));
        }
        "cursor.clickSound" => {
            root.insert("cursorClickSound", Value::from(cursor.click_sound.as_str()));
        }
        "cursor.rotateOnXMovementRatio" => {
            root.insert("cursorRotateOnXMovementRatio", Value::from(cursor.rotate_on_x_movement_ratio));
        }
        "keystrokes.enabled" => {
            root.insert("keystrokesEnabled", Value::from(keystrokes.enabled));
        }
        "keystrokes.position" => {
            root.insert("keystrokesPosition", Value::from(keystrokes.position.as_str()));
        }
        "keystrokes.size" => {
            root.insert("keystrokesSize", Value::from(keystrokes.size));
        }
        "keystrokes.holdMs" => {
            root.insert("keystrokesHoldMs", Value::from(keystrokes.hold_ms));
        }
        "export.quality" => {
            root.insert("exportQuality", Value::from(project.export_settings.quality.as_str()));
        }
        _ => {}
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::compat::qjson;
    use crate::project::Project;

    fn root(entries: Vec<(&str, Value)>) -> Object {
        Object::from_iter(entries)
    }

    /// The panel renders its defaults from manifest.json; the editor starts a
    /// new project from these values. A change on one side must not silently
    /// disagree with the other.
    #[test]
    fn the_style_defaults_match_the_manifest() {
        let text = std::fs::read_to_string("../../../manifest.json").expect("manifest.json");
        let manifest = qjson::from_json(text.as_bytes()).expect("manifest JSON").to_object();
        let defaults = manifest.value("barWidget").to_object().value("defaults").to_object();
        let project = Project::defaults("demo", 0.0);
        let cursor = &project.cursor;
        let keystrokes = &project.keystrokes;

        assert_eq!(defaults.value("cursor").to_bool(false), cursor.visible);
        assert_eq!(defaults.value("cursorSize").to_double(0.0), cursor.size);
        assert_eq!(defaults.value("cursorStyle").to_string_or(""), cursor.style);
        assert_eq!(defaults.value("cursorSmoothing").to_bool(false), cursor.smoothing);
        assert_eq!(defaults.value("cursorSpringMass").to_double(0.0), cursor.spring.mass);
        assert_eq!(defaults.value("cursorSpringStiffness").to_double(0.0), cursor.spring.stiffness);
        assert_eq!(defaults.value("cursorSpringDamping").to_double(0.0), cursor.spring.damping);
        assert_eq!(defaults.value("cursorClickShrink").to_double(0.0), cursor.click_shrink);
        assert_eq!(defaults.value("cursorHideIdleMs").to_int(0), cursor.hide_when_idle_ms);
        assert_eq!(defaults.value("cursorRingColor").to_string_or(""), cursor.ring_color.name());
        assert_eq!(defaults.value("cursorClickSound").to_string_or(""), cursor.click_sound);
        assert_eq!(defaults.value("cursorRotateOnXMovementRatio").to_double(0.0), cursor.rotate_on_x_movement_ratio);
        assert_eq!(defaults.value("keystrokesEnabled").to_bool(false), keystrokes.enabled);
        assert_eq!(defaults.value("keystrokesPosition").to_string_or(""), keystrokes.position);
        assert_eq!(defaults.value("keystrokesSize").to_double(0.0), keystrokes.size);
        assert_eq!(defaults.value("keystrokesHoldMs").to_int(0), keystrokes.hold_ms);
    }

    #[test]
    fn applies_every_shared_cursor_key() {
        let mut project = Project::defaults("demo", 1.0);
        apply_json(
            &root(vec![
                ("cursor", false.into()),
                ("cursorSize", 2.25.into()),
                ("cursorStyle", "dot".into()),
                ("cursorSmoothing", false.into()),
                ("cursorSpringMass", 1.5.into()),
                ("cursorSpringStiffness", 900.into()),
                ("cursorSpringDamping", 60.into()),
                ("cursorClickShrink", 0.5.into()),
                ("defaultsVersion", 3.into()),
                ("cursorHideIdleMs", 1500.into()),
                ("cursorRingColor", "#ff0000".into()),
                ("cursorClickSound", "soft".into()),
                ("cursorRotateOnXMovementRatio", 0.25.into()),
                ("keystrokesEnabled", true.into()),
                ("keystrokesPosition", "top-right".into()),
                ("keystrokesSize", 1.5.into()),
                ("keystrokesHoldMs", 1200.into()),
            ]),
            &mut project,
        );
        assert!(!project.cursor.visible);
        assert_eq!(project.cursor.size, 2.25);
        assert_eq!(project.cursor.style, "dot");
        assert!(!project.cursor.smoothing);
        assert_eq!(project.cursor.spring.mass, 1.5);
        assert_eq!(project.cursor.spring.stiffness, 900.0);
        assert_eq!(project.cursor.spring.damping, 60.0);
        assert_eq!(project.cursor.click_effect, "ripple");
        assert_eq!(project.cursor.click_shrink, 0.5);
        assert_eq!(project.cursor.hide_when_idle_ms, 1500);
        assert_eq!(project.cursor.ring_color.name(), "#ff0000");
        assert_eq!(project.cursor.click_sound, "soft");
        assert_eq!(project.cursor.rotate_on_x_movement_ratio, 0.25);
        assert!(project.keystrokes.enabled);
        assert_eq!(project.keystrokes.position, "top-right");
        assert_eq!(project.keystrokes.size, 1.5);
        assert_eq!(project.keystrokes.hold_ms, 1200);
    }

    #[test]
    fn saving_idle_hiding_never_lowers_a_newer_defaults_version() {
        let mut project = Project::defaults("demo", 1.0);
        project.cursor.hide_when_idle_ms = 3000;
        let mut root = Object::new();
        root.insert("defaultsVersion", Value::from(4));
        root.insert("openEditor", Value::from(false));
        write_path(&mut root, &project, "cursor.hideWhenIdleMs");
        assert_eq!(root.value("defaultsVersion").to_int(0), 4);
        assert!(!root.value("openEditor").to_bool(true));

        let mut legacy = Object::new();
        write_path(&mut legacy, &project, "cursor.hideWhenIdleMs");
        assert_eq!(legacy.value("defaultsVersion").to_int(0), 3);
    }

    #[test]
    fn export_quality_is_shared_but_frame_rate_and_size_stay_with_the_take() {
        let mut project = Project::defaults("demo", 1.0);
        project.export_settings.fps = 120;
        project.export_settings.height = 1440;
        project.export_settings.quality = "studio".into();
        let mut root = Object::new();
        for path in ["export.fps", "export.height", "export.quality"] {
            write_path(&mut root, &project, path);
        }
        assert!(root.value("fps").is_undefined());
        assert!(root.value("resolution").is_undefined());
        assert!(root.value("defaultsVersion").is_undefined());
        assert_eq!(root.value("exportQuality").to_string_or(""), "studio");
    }

    #[test]
    fn the_old_show_shortcuts_switch_fills_in_for_the_overlay() {
        let mut project = Project::defaults("demo", 1.0);
        apply_json(&root(vec![("showShortcuts", true.into())]), &mut project);
        assert!(project.keystrokes.enabled);
        let mut explicit = Project::defaults("demo", 1.0);
        apply_json(
            &root(vec![("showShortcuts", true.into()), ("keystrokesEnabled", false.into())]),
            &mut explicit,
        );
        assert!(!explicit.keystrokes.enabled);
    }

    #[test]
    fn accepts_panel_switch_spellings_for_shared_booleans() {
        let mut project = Project::defaults("demo", 1.0);
        apply_json(&root(vec![("cursor", "off".into()), ("cursorSmoothing", "off".into())]), &mut project);
        assert!(!project.cursor.visible);
        assert!(!project.cursor.smoothing);

        let mut enabled = Project::defaults("demo", 1.0);
        enabled.cursor.visible = false;
        apply_json(&root(vec![("cursor", "on".into())]), &mut enabled);
        assert!(enabled.cursor.visible);
    }

    #[test]
    fn absent_keys_keep_the_editor_defaults() {
        let mut project = Project::defaults("demo", 1.0);
        let defaults = Project::defaults("demo", 1.0);
        apply_json(&root(vec![("cursorSize", 2.0.into())]), &mut project);
        assert_eq!(project.cursor.size, 2.0);
        assert_eq!(project.cursor.style, defaults.cursor.style);
        assert_eq!(project.keystrokes.position, defaults.keystrokes.position);
    }

    #[test]
    fn writes_every_shared_key_and_keeps_the_recorder_settings() {
        let mut project = Project::defaults("demo", 1.0);
        project.cursor.size = 1.75;
        project.cursor.style = "hand".into();
        project.cursor.hide_when_idle_ms = 3000;
        project.keystrokes.enabled = true;
        project.keystrokes.hold_ms = 600;
        let existing = root(vec![
            ("fps", 30.into()),
            ("keystrokesPosition", "bottom-left".into()),
        ]);
        let merged = json_for(&project, &existing);
        assert_eq!(merged.value("fps").to_int(0), 30);
        assert_eq!(merged.value("cursorSize").to_double(0.0), 1.75);
        assert_eq!(merged.value("cursorStyle").to_string_or(""), "hand");
        assert_eq!(merged.value("cursorHideIdleMs").to_int(0), 3000);
        assert!(merged.value("keystrokesEnabled").to_bool(false));
        assert_eq!(merged.value("keystrokesHoldMs").to_int(0), 600);
    }

    #[test]
    fn a_new_project_starts_with_the_omareel_click_ring() {
        let project = Project::defaults("demo", 1.0);
        assert_eq!(project.cursor.click_effect, "ripple");
        assert!(!project.keystrokes.enabled);
    }

    #[test]
    fn rejects_unknown_styles_and_positions() {
        let mut project = Project::defaults("demo", 1.0);
        let style = project.cursor.style.clone();
        let position = project.keystrokes.position.clone();
        apply_json(
            &root(vec![
                ("cursorStyle", "sparkles".into()),
                ("keystrokesPosition", "middle".into()),
                ("cursorRingColor", "not-a-color".into()),
            ]),
            &mut project,
        );
        assert_eq!(project.cursor.style, style);
        assert_eq!(project.keystrokes.position, position);
        assert!(project.cursor.ring_color.is_valid());
    }
}
