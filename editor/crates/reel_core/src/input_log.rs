//! The recorder's input log, `input.jsonl` (`InputLog`).

use crate::compat::geometry::PointF;
use crate::compat::{qdir, qfile, qjson};
use std::path::Path;

#[derive(Clone, Copy, Debug, Default, PartialEq, Eq)]
pub enum InputKind {
    #[default]
    Move,
    ButtonDown,
    ButtonUp,
    Scroll,
    KeyDown,
    KeyUp,
    Visibility,
}

#[derive(Clone, Debug, Default, PartialEq)]
pub struct InputEvent {
    pub monotonic_us: i64,
    /// Seconds since the first captured frame.
    pub time: f64,
    pub kind: InputKind,
    pub position: PointF,
    pub button: String,
    pub dx: f64,
    pub dy: f64,
    pub key_code: i32,
    pub key_name: String,
    /// What the recording keyboard's layout prints on the key (a key down's `label`); empty in
    /// recordings from before the recorder read the layout, or when it could not.
    pub key_label: String,
    pub modifiers: Vec<String>,
    /// The source pointer's visibility for a `Visibility` event. Legacy
    /// unversioned events followed Hyprland's own key/idle hiding, so they read
    /// as visible; version 2 events carry the client pointer's visibility.
    pub visible: bool,
}

#[derive(Clone, Debug, Default, PartialEq)]
pub struct InputLog {
    events: Vec<InputEvent>,
}

fn kind_for(kind: &str) -> InputKind {
    match kind {
        "d" => InputKind::ButtonDown,
        "u" => InputKind::ButtonUp,
        "s" => InputKind::Scroll,
        "kd" => InputKind::KeyDown,
        "ku" => InputKind::KeyUp,
        "v" => InputKind::Visibility,
        _ => InputKind::Move,
    }
}

impl InputLog {
    /// Reads `input.jsonl`, keeping events from `first_frame_us` to `duration` seconds later
    /// (no end when `duration` is negative). An unreadable file or an invalid line gives an
    /// error, and no events.
    pub fn load(input_path: impl AsRef<Path>, first_frame_us: i64, duration: f64) -> Result<InputLog, String> {
        Self::load_with_key_origin(input_path, first_frame_us, duration, None)
    }

    /// [`load`], with an optional wall-clock origin for keyboard events written by recorders
    /// before the keyboard log used the bundle's CLOCK_MONOTONIC clock. An event far outside
    /// the take is shifted onto the take clock; normal events pass through.
    fn load_with_key_origin(
        input_path: impl AsRef<Path>,
        first_frame_us: i64,
        duration: f64,
        key_origin_us: Option<i64>,
    ) -> Result<InputLog, String> {
        let bytes = qfile::read_all(input_path)?;
        let mut result = InputLog::default();
        for (index, line) in qfile::lines(&bytes).enumerate() {
            let line = qfile::trimmed(line);
            if line.is_empty() {
                continue;
            }
            let object = match qjson::from_json(line) {
                Ok(qjson::Value::Object(object)) => object,
                Ok(_) => return Err(format!("Invalid JSON on line {}: no error occurred", index + 1)),
                Err(error) => return Err(format!("Invalid JSON on line {}: {}", index + 1, error.error_string())),
            };
            let kind = kind_for(&object.value("k").to_string_or(""));
            let mut monotonic_us = object.value("t").to_variant_long_long();
            if let Some(origin) = key_origin_us {
                // CLOCK_REALTIME is decades away from CLOCK_MONOTONIC, so a key event that
                // far from the capture is an old wall-clock stamp, not a real future event.
                if matches!(kind, InputKind::KeyDown | InputKind::KeyUp)
                    && monotonic_us.wrapping_sub(first_frame_us).abs() > 1_000_000_000_000
                {
                    monotonic_us = first_frame_us.wrapping_add(monotonic_us.wrapping_sub(origin));
                }
            }
            let time = monotonic_us.wrapping_sub(first_frame_us) as f64 / 1_000_000.0;
            if time < 0.0 || (duration >= 0.0 && time > duration) {
                continue;
            }
            let visible = if kind == InputKind::Visibility && object.value("version").to_int(0) < 2 {
                true
            } else {
                object.value("visible").to_bool(true)
            };
            result.events.push(InputEvent {
                monotonic_us,
                time,
                kind,
                position: PointF::new(object.value("x").to_double(0.0), object.value("y").to_double(0.0)),
                button: object.value("b").to_string_or(""),
                dx: object.value("dx").to_double(0.0),
                dy: object.value("dy").to_double(0.0),
                key_code: object.value("code").to_int(0),
                key_name: object.value("name").to_string_or(""),
                key_label: object.value("label").to_string_or(""),
                modifiers: object.value("mods").to_array().iter().map(|m| m.to_string_or("")).collect(),
                visible,
            });
        }
        Ok(result)
    }

    /// Reads a bundle's input log, timed from `capture.json`'s first frame. Without a
    /// `duration`, events after the recording stopped are dropped.
    pub fn load_bundle(bundle_path: &str, duration: f64) -> Result<InputLog, String> {
        let capture = qfile::read_all(format!("{bundle_path}/capture.json"))?;
        let object = qjson::object_from_json(&capture).unwrap_or_default();
        let first = object.value("first_frame_us").to_variant_long_long();
        let mut duration = duration;
        if duration < 0.0 {
            let stopped = object.value("stopped_us").to_variant_long_long();
            if stopped > first {
                duration = stopped.wrapping_sub(first) as f64 / 1_000_000.0;
            }
        }
        // Old keyboard logs used CLOCK_REALTIME. The take start is the screen's save mtime
        // minus the video duration, which is close enough to put the pills back on the
        // timeline. New logs already carry monotonic stamps and pass through unchanged.
        let screen = format!("{bundle_path}/screen.mp4");
        let mtime_ms = qdir::FileInfo::new(screen).last_modified_msecs();
        let key_origin = (mtime_ms > 0 && duration > 0.0)
            .then(|| mtime_ms * 1_000 - (duration * 1_000_000.0).round() as i64);
        InputLog::load_with_key_origin(format!("{bundle_path}/input.jsonl"), first, duration, key_origin)
    }

    pub fn events(&self) -> &[InputEvent] {
        &self.events
    }

    pub fn moves(&self) -> Vec<InputEvent> {
        self.events.iter().filter(|e| e.kind == InputKind::Move).cloned().collect()
    }

    /// Button presses, optionally only the left and right buttons.
    pub fn click_downs(&self, left_right_only: bool) -> Vec<InputEvent> {
        self.events
            .iter()
            .filter(|e| e.kind == InputKind::ButtonDown)
            .filter(|e| !left_right_only || e.button == "left" || e.button == "right")
            .cloned()
            .collect()
    }

    pub fn key_count(&self) -> usize {
        self.events.iter().filter(|e| e.kind == InputKind::KeyDown).count()
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    const FIXTURES: &str = concat!(env!("CARGO_MANIFEST_DIR"), "/../../tests/fixtures");

    // tests/test_inputlog.cpp
    #[test]
    fn parses_converts_and_trims() {
        let log = InputLog::load(format!("{FIXTURES}/input.jsonl"), 1_000_000, 1.0).unwrap();
        assert_eq!(log.events().len(), 4);
        assert_eq!(log.moves().len(), 1);
        assert_eq!(log.events()[0].time, 0.0);
        assert_eq!(log.click_downs(false).len(), 1);
        assert_eq!(log.key_count(), 1);
        assert_eq!(log.events()[2].modifiers, ["ctrl"]);
    }

    #[test]
    fn a_bad_line_or_missing_file_is_an_error() {
        let dir = std::env::temp_dir().join(format!("reel-inputlog-{}", std::process::id()));
        std::fs::create_dir_all(&dir).unwrap();
        let path = dir.join("input.jsonl");
        std::fs::write(&path, "{\"t\":1}\n\n{\"t\":2\n").unwrap();
        assert_eq!(InputLog::load(&path, 0, -1.0).unwrap_err(), "Invalid JSON on line 3: unterminated object");
        assert_eq!(InputLog::load(dir.join("missing"), 0, -1.0).unwrap_err(), "No such file or directory");
        std::fs::remove_dir_all(&dir).unwrap();
    }

    #[test]
    fn old_realtime_keys_move_onto_the_take_clock() {
        let dir = std::env::temp_dir().join(format!("reel-inputlog-clock-{}", std::process::id()));
        std::fs::create_dir_all(&dir).unwrap();
        let path = dir.join("input.jsonl");
        let origin = 1_797_100_000_000_000_i64;
        std::fs::write(
            &path,
            format!(
                "{{\"t\":{},\"k\":\"kd\",\"code\":29,\"name\":\"KEY_LEFTCTRL\"}}\n\
                 {{\"t\":{},\"k\":\"ku\",\"code\":29}}\n",
                origin + 2_000_000,
                origin + 2_100_000
            ),
        )
        .unwrap();
        let log = InputLog::load_with_key_origin(&path, 1_000_000, 10.0, Some(origin)).unwrap();
        assert!((log.events()[0].time - 2.0).abs() < 1e-9);
        assert!((log.events()[1].time - 2.1).abs() < 1e-9);
        assert_eq!(log.events()[0].monotonic_us, 3_000_000);
        std::fs::remove_dir_all(&dir).unwrap();
    }

    #[test]
    fn visibility_events_parse_and_default_visible() {
        let dir = std::env::temp_dir().join(format!("reel-inputlog-visibility-{}", std::process::id()));
        std::fs::create_dir_all(&dir).unwrap();
        let path = dir.join("input.jsonl");
        std::fs::write(
            &path,
            "{\"t\":1,\"k\":\"v\",\"version\":2,\"visible\":false}\n\
             {\"t\":2,\"k\":\"v\",\"version\":2,\"visible\":true}\n\
             {\"t\":3,\"k\":\"v\",\"version\":2}\n",
        )
        .unwrap();
        let log = InputLog::load(&path, 0, -1.0).unwrap();
        assert_eq!(log.events().len(), 3);
        assert!(log.events().iter().all(|e| e.kind == InputKind::Visibility));
        assert_eq!(
            log.events().iter().map(|e| e.visible).collect::<Vec<_>>(),
            [false, true, true]
        );
        assert!(log.moves().is_empty());

        // Unversioned events came from the old compositor-render check,
        // which also hid the pointer on key presses and idle timeouts.
        std::fs::write(
            &path,
            "{\"t\":1,\"k\":\"v\",\"visible\":false}\n\
             {\"t\":2,\"k\":\"v\",\"visible\":true}\n",
        )
        .unwrap();
        let legacy = InputLog::load(&path, 0, -1.0).unwrap();
        assert_eq!(legacy.events().len(), 2);
        assert!(legacy.events().iter().all(|e| e.visible));
        std::fs::remove_dir_all(&dir).unwrap();
    }

    #[test]
    fn a_key_down_may_carry_its_layout_label() {
        let dir = std::env::temp_dir().join(format!("reel-inputlog-label-{}", std::process::id()));
        std::fs::create_dir_all(&dir).unwrap();
        let path = dir.join("input.jsonl");
        std::fs::write(
            &path,
            "{\"t\":1,\"k\":\"kd\",\"code\":16,\"name\":\"KEY_Q\",\"label\":\"A\",\"mods\":[\"ctrl\"]}\n\
             {\"t\":2,\"k\":\"kd\",\"code\":30,\"name\":\"KEY_A\",\"mods\":[\"ctrl\"]}\n",
        )
        .unwrap();
        let log = InputLog::load(&path, 0, -1.0).unwrap();
        assert_eq!((log.events()[0].key_name.as_str(), log.events()[0].key_label.as_str()), ("KEY_Q", "A"));
        assert_eq!(log.events()[1].key_label, "");
        std::fs::remove_dir_all(&dir).unwrap();
    }
}
