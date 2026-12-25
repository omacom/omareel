//! The panel and the editor share the recorder's settings file. These cases
//! keep that file intact: only the values the editor actually changed are
//! written, and a new project reads the panel's choices.

use reel_core::compat::qjson::{self, Object, Value};
use reel_core::project::Project;
use reel_core::shared_style;
use std::path::PathBuf;
use std::sync::{Mutex, MutexGuard, PoisonError};

static ENVIRONMENT: Mutex<()> = Mutex::new(());

struct Config {
    path: PathBuf,
    previous: Option<std::ffi::OsString>,
    _lock: MutexGuard<'static, ()>,
}

impl Config {
    fn new(name: &str) -> Config {
        let lock = ENVIRONMENT.lock().unwrap_or_else(PoisonError::into_inner);
        let path = std::env::temp_dir().join(format!("reel-shared-{name}-{}", std::process::id()));
        let _ = std::fs::remove_dir_all(&path);
        std::fs::create_dir_all(path.join("omarchy")).unwrap();
        let previous = std::env::var_os("XDG_CONFIG_HOME");
        // SAFETY: the lock keeps this binary's other test out; nothing else here reads the
        // environment meanwhile.
        unsafe { std::env::set_var("XDG_CONFIG_HOME", &path) };
        Config { path, previous, _lock: lock }
    }

    fn settings(&self) -> PathBuf {
        self.path.join("omarchy/reel.json")
    }
}

impl Drop for Config {
    fn drop(&mut self) {
        // SAFETY: as in new; the lock is still held.
        unsafe {
            match self.previous.take() {
                Some(value) => std::env::set_var("XDG_CONFIG_HOME", value),
                None => std::env::remove_var("XDG_CONFIG_HOME"),
            }
        }
        let _ = std::fs::remove_dir_all(&self.path);
    }
}

fn read(path: &PathBuf) -> Object {
    match qjson::from_json(&std::fs::read(path).unwrap()) {
        Ok(Value::Object(object)) => object,
        _ => Object::new(),
    }
}

#[test]
fn a_new_project_reads_the_panels_cursor_and_keystroke_defaults() {
    let config = Config::new("read");
    std::fs::write(
        config.settings(),
        r#"{"fps":30,"cursorSize":2.25,"cursorStyle":"dot",
            "keystrokesEnabled":true,"keystrokesPosition":"top-right","keystrokesHoldMs":1200}"#,
    )
    .unwrap();
    let mut project = Project::defaults("demo", 1.0);
    shared_style::apply_to(&mut project);
    assert_eq!(project.cursor.size, 2.25);
    assert_eq!(project.cursor.style, "dot");
    assert_eq!(project.cursor.click_effect, "ripple");
    assert!(project.keystrokes.enabled);
    assert_eq!(project.keystrokes.position, "top-right");
    assert_eq!(project.keystrokes.hold_ms, 1200);
}

#[test]
fn the_editor_accepts_the_omarchy_cursor_sets() {
    let config = Config::new("omarchy-cursor-sets");
    for style in ["kite", "arcade", "adwaita"] {
        std::fs::write(
            config.settings(),
            format!(r#"{{"fps":30,"cursorStyle":"{style}"}}"#),
        )
        .unwrap();
        let mut project = Project::defaults("demo", 1.0);
        shared_style::apply_to(&mut project);
        assert_eq!(project.cursor.style, style);
    }
}

#[test]
fn the_editor_writes_only_the_values_it_changed() {
    let config = Config::new("write");
    std::fs::write(
        config.settings(),
        r#"{"fps":30,"cursorStyle":"hand","keystrokesEnabled":false}"#,
    )
    .unwrap();
    let mut project = Project::defaults("demo", 1.0);
    project.cursor.size = 1.75;
    shared_style::save_paths(&project, &["cursor.size".to_owned()]);

    let saved = read(&config.settings());
    assert_eq!(saved.value("fps").to_int(0), 30, "the recorder's own settings must survive");
    assert_eq!(saved.value("cursorSize").to_double(0.0), 1.75);
    assert_eq!(saved.value("cursorStyle").to_string_or(""), "hand", "an unchanged value must not be pushed");
    assert!(!saved.contains("keystrokesHoldMs"), "an unchanged key must not be added");
}

#[test]
fn export_quality_is_shared_but_frame_rate_and_size_stay_with_the_take() {
    let config = Config::new("export");
    std::fs::write(
        config.settings(),
        r#"{"fps":30,"resolution":"1920x1080","exportQuality":"social"}"#,
    )
    .unwrap();
    let mut project = Project::defaults("demo", 1.0);
    project.export_settings.fps = 120;
    project.export_settings.height = 1440;
    project.export_settings.quality = "studio".into();
    shared_style::save_paths(
        &project,
        &["export.fps".to_owned(), "export.height".to_owned(), "export.quality".to_owned()],
    );

    assert!(!shared_style::SHARED_PATHS.contains(&"export.fps"));
    assert!(!shared_style::SHARED_PATHS.contains(&"export.height"));
    assert!(shared_style::SHARED_PATHS.contains(&"export.quality"));
    let saved = read(&config.settings());
    assert_eq!(saved.value("fps").to_int(0), 30, "an export rate must not change capture");
    assert_eq!(
        saved.value("resolution").to_string_or(""),
        "1920x1080",
        "an export size must not change capture"
    );
    assert_eq!(saved.value("exportQuality").to_string_or(""), "studio");
}

#[test]
fn cursor_visibility_round_trips_with_the_panel() {
    let config = Config::new("cursor-visible");
    std::fs::write(config.settings(), r#"{"fps":30,"cursor":false}"#).unwrap();
    let mut project = Project::defaults("demo", 1.0);
    shared_style::apply_to(&mut project);
    assert!(!project.cursor.visible, "a new project should read the panel's off switch");

    project.cursor.visible = true;
    shared_style::save_paths(&project, &["cursor.visible".to_owned()]);
    let saved = read(&config.settings());
    assert!(saved.value("cursor").to_bool(false));
    assert_eq!(saved.value("fps").to_int(0), 30, "the recorder's settings must survive");
}

#[test]
fn saving_idle_hiding_keeps_version_four_and_the_editor_opt_out() {
    let config = Config::new("idle-version");
    std::fs::write(
        config.settings(),
        r#"{"defaultsVersion":4,"openEditor":false,"cursorHideIdleMs":-1}"#,
    )
    .unwrap();
    let mut project = Project::defaults("demo", 1.0);
    project.cursor.hide_when_idle_ms = 2500;
    shared_style::save_paths(&project, &["cursor.hideWhenIdleMs".to_owned()]);

    let saved = read(&config.settings());
    assert_eq!(saved.value("defaultsVersion").to_int(0), 4);
    assert!(!saved.value("openEditor").to_bool(true));
    assert_eq!(saved.value("cursorHideIdleMs").to_int(0), 2500);
}

#[test]
fn the_click_effect_stays_in_the_project() {
    let config = Config::new("effect");
    let mut project = Project::defaults("demo", 1.0);
    project.cursor.click_effect = "circle".into();
    shared_style::save_paths(&project, &["cursor.size".to_owned()]);
    let saved = read(&config.settings());
    assert!(!saved.contains("clickEffects"));
}
