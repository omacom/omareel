//! Opening a bundle (`Editor::loadBundle` and the helpers at the top of Editor.cpp), and
//! bringing an inserted video into it (`importInsert`, `cloneOrCopy`).

use crate::compat::cpp;
use crate::compat::qdir::{self, FileInfo};
use crate::compat::qfile;
use crate::compat::qjson::{self, Object};
use crate::compat::qlog;
use crate::compat::qnumber;
use crate::compat::qprocess;
use crate::compat::qstring;
use crate::input_log::InputLog;
use crate::project::{sanitized_media_path, Clip, Project};
use crate::zoom_timeline;
use std::collections::HashMap;
use std::ffi::CString;
use std::sync::Arc;

/// What an inserted video holds, as `probeVideo` reports it (MediaProbe's `VideoInfo`).
pub use crate::media_probe::VideoInfo;

/// `probeVideo(path, &error)`: the video's facts, or the error it set (its result is then a
/// default `VideoInfo`).
pub type ProbeVideo = Arc<dyn Fn(&str) -> Result<VideoInfo, String> + Send + Sync>;

/// Editor.cpp's own `MediaInfo`, what its `probe` reads of `screen.mp4` and `camera.mp4`. It
/// differs from MediaProbe's: the frame rate defaults to 60 and comes from `r_frame_rate`.
#[derive(Clone, Copy, Debug, PartialEq)]
pub struct MediaInfo {
    pub width: i32,
    pub height: i32,
    pub duration: f64,
    pub fps: f64,
    pub audio: bool,
}

impl Default for MediaInfo {
    fn default() -> MediaInfo {
        MediaInfo { width: 0, height: 0, duration: 0.0, fps: 60.0, audio: false }
    }
}

/// Editor.cpp's `probe(path, &error)` for the recording and the camera.
pub type ProbeMedia = Arc<dyn Fn(&str) -> Result<MediaInfo, String> + Send + Sync>;

/// How the document learns about videos: Editor.cpp's `probe` for the recording and the camera,
/// and MediaProbe's `probeVideo` for inserted videos.
#[derive(Clone)]
pub struct Probes {
    pub media: ProbeMedia,
    pub video: ProbeVideo,
}

impl Probes {
    /// Editor.cpp's ffprobe [`probe`] for the recording, and `video` for inserted videos.
    pub fn new(video: ProbeVideo) -> Probes {
        Probes { media: Arc::new(probe), video }
    }
}

/// Editor.cpp's `fraction`: `"a/b"` as a / b when b reads as non-zero, otherwise the whole text
/// as a number (0 when it isn't one).
pub fn fraction(text: &str) -> f64 {
    let to_double = |s: &str| qnumber::to_double_with_ok(s).0;
    let parts: Vec<&str> = text.split('/').collect();
    if parts.len() == 2 && to_double(parts[1]) != 0.0 {
        to_double(parts[0]) / to_double(parts[1])
    } else {
        to_double(text)
    }
}

/// The `ffprobe` arguments Editor.cpp's `probe` runs with (before the path).
pub const PROBE_ARGS: [&str; 6] =
    ["-v", "error", "-show_entries", "stream=codec_type,width,height,r_frame_rate:format=duration", "-of", "json"];

/// Editor.cpp's `probe(path, &error)`: runs ffprobe for up to 15 s. A failure gives ffprobe's
/// trimmed stderr, which is empty when it could not start or timed out.
pub fn probe(path: &str) -> Result<MediaInfo, String> {
    // In process when FFmpeg's libraries can read the file (and its first video stream has a
    // size, as parse_probe would take it); ffprobe otherwise, for its message.
    if let Ok(found) = crate::media_av::probe(path) {
        if found.width > 0 || !found.has_video {
            let info = MediaInfo {
                width: found.width,
                height: found.height,
                fps: fraction(&found.frame_rate_text),
                duration: found.format_duration.unwrap_or(0.0),
                audio: found.has_audio,
            };
            if info.width <= 0 || info.height <= 0 || info.duration <= 0.0 {
                return Err("screen.mp4 has invalid metadata".into());
            }
            return Ok(info);
        }
    }
    let mut args: Vec<&str> = PROBE_ARGS.to_vec();
    args.push(path);
    match qprocess::run("ffprobe", &args, 15000) {
        Some(finished) if finished.exit_code == 0 => parse_probe(&finished.stdout),
        Some(finished) => Err(trimmed_utf8(&finished.stderr)),
        None => Err(String::new()),
    }
}

/// `QString::fromUtf8(bytes).trimmed()` (`QChar::isSpace` is Unicode's White_Space).
fn trimmed_utf8(bytes: &[u8]) -> String {
    qdir::decode_utf8_lossy(bytes).trim_matches(char::is_whitespace).to_owned()
}

/// What `probe` makes of ffprobe's JSON: the first video stream with a width gives the size and
/// `r_frame_rate`, any audio stream sets `audio`, and the format gives the duration. An
/// unreadable document reads as empty.
pub fn parse_probe(stdout: &[u8]) -> Result<MediaInfo, String> {
    let root = qjson::object_from_json(stdout).unwrap_or_default();
    let mut info = MediaInfo {
        duration: qnumber::to_double_with_ok(&root.value("format").to_object().value("duration").to_string_or("")).0,
        ..MediaInfo::default()
    };
    for entry in root.value("streams").to_array() {
        let stream = entry.to_object();
        let codec = stream.value("codec_type");
        if codec.as_str() == Some("video") && info.width == 0 {
            info.width = stream.value("width").to_int(0);
            info.height = stream.value("height").to_int(0);
            info.fps = fraction(&stream.value("r_frame_rate").to_string_or(""));
        } else if codec.as_str() == Some("audio") {
            info.audio = true;
        }
    }
    // A NaN duration passes, as in the C++.
    if info.width <= 0 || info.height <= 0 || info.duration <= 0.0 {
        return Err("screen.mp4 has invalid metadata".into());
    }
    Ok(info)
}

/// Editor.cpp's `aspectRatio`: the project's aspect, or the cropped recording's for "auto".
pub fn aspect_ratio(project: &Project, width: i32, height: i32) -> f64 {
    match project.aspect.as_str() {
        "16:9" => 16.0 / 9.0,
        "1:1" => 1.0,
        "4:3" => 4.0 / 3.0,
        "9:16" => 9.0 / 16.0,
        "3:4" => 3.0 / 4.0,
        "4:5" => 4.0 / 5.0,
        _ => f64::from(width) * project.crop.width / cpp::max(1.0, f64::from(height) * project.crop.height),
    }
}

/// The webcam recording beside the screen, as `loadBundle` found it.
#[derive(Clone, Copy, Debug, Default, PartialEq)]
pub struct CameraRecording {
    pub width: i32,
    pub height: i32,
    pub fps: f64,
    pub duration: f64,
    /// Seconds the camera's first frame came after the screen's (`capture.json`).
    pub offset: f64,
}

/// What `loadBundle` learned about the recording (the C++ members it set besides the project).
#[derive(Clone, Debug, PartialEq)]
pub struct Recording {
    /// `QDir(bundlePath).absolutePath()`.
    pub bundle_path: String,
    pub source_duration: f64,
    pub source_width: i32,
    pub source_height: i32,
    pub capture_scale: f64,
    pub fps: f64,
    /// The take's recorded frame rate from `capture.json` (`fps` in the file).
    /// `fps` above stays the media's probed rate for playback and motion.
    pub capture_fps: f64,
    pub has_audio: bool,
    pub has_desktop_audio: bool,
    pub has_microphone_audio: bool,
    pub camera: Option<CameraRecording>,
}

impl Default for Recording {
    fn default() -> Recording {
        Recording {
            bundle_path: String::new(),
            source_duration: 0.0,
            source_width: 0,
            source_height: 0,
            capture_scale: 1.0,
            fps: 60.0,
            capture_fps: 60.0,
            has_audio: false,
            has_desktop_audio: false,
            has_microphone_audio: false,
            camera: None,
        }
    }
}

/// Everything `loadBundle` read.
#[derive(Clone, Debug)]
pub struct Bundle {
    pub recording: Recording,
    pub project: Project,
    pub input: InputLog,
    /// What `probeVideo` said of each inserted video the project uses (`m_inserts`).
    pub inserts: HashMap<String, VideoInfo>,
    /// There was no `project.json`: the project is new, its zooms were generated, and it is
    /// dirty with the autosave timer running.
    pub new_project: bool,
    /// The recorder saved this take in raw mode. A new project starts without automatic zooms,
    /// click ring, or keystroke pills; the panels can still add any of them.
    pub raw_capture: bool,
    /// The panel's Record cursor choice frozen when the take was recorded, when present.
    pub capture_cursor: Option<bool>,
}

/// The panel's Record cursor choice frozen into `capture.json`, if this is a
/// newer take that recorded it. Older bundles return `None` and follow the
/// shared editor setting.
pub fn captured_cursor(capture: &Object) -> Option<bool> {
    let value = capture.value("cursor");
    value.is_bool().then(|| value.to_bool(false))
}

/// Applies the frozen recording cursor choice over the shared cursor style.
pub fn apply_capture_cursor(project: &mut Project, cursor: Option<bool>) {
    if let Some(visible) = cursor {
        project.cursor.visible = visible;
    }
}

/// `QFile::open(ReadOnly)` then `readAll()`, ignoring a read error after the open as Qt does.
fn read_if_openable(path: &str) -> Option<Vec<u8>> {
    use std::io::Read;
    let mut file = qfile::open_read(path).ok()?;
    let mut bytes = Vec::new();
    let _ = file.read_to_end(&mut bytes);
    Some(bytes)
}

/// The name a new project takes: the bundle's directory name without `.reel` or the older
/// `.omarecord`.
pub fn bundle_project_name(bundle_path: &str) -> String {
    let name = FileInfo::new(bundle_path).file_name();
    if let Some(stripped) = name.strip_suffix(".reel") {
        stripped.to_owned()
    } else if let Some(stripped) = name.strip_suffix(".omareel") {
        stripped.to_owned()
    } else if let Some(stripped) = name.strip_suffix(".omarecord") {
        stripped.to_owned()
    } else {
        name
    }
}

/// The file an open editor holds an advisory lock on, so the recorder can tell
/// that a take is being edited before it renames or trashes the bundle.
pub const OPEN_LOCK_NAME: &str = ".open.lock";

#[derive(Clone, Copy, PartialEq, Eq)]
enum LockKind {
    Shared,
    Exclusive,
}

/// Holds this process's claim on a bundle until dropped. The first lock takes
/// the flock; another lock in the same process shares it, so tests and a
/// second in-process window cannot fight over it. Shared locks may coexist
/// across processes; the exclusive editor and destructive locks exclude them.
/// The flock is released when the last guard drops.
pub struct BundleLock {
    path: String,
}

struct OpenBundle {
    count: usize,
    kind: LockKind,
    _file: Option<std::fs::File>,
}

impl Drop for BundleLock {
    fn drop(&mut self) {
        let mut open = OPEN_BUNDLES.lock().unwrap_or_else(std::sync::PoisonError::into_inner);
        let remove = if let Some(entry) = open.get_mut(&self.path) {
            entry.count = entry.count.saturating_sub(1);
            entry.count == 0
        } else {
            false
        };
        if remove {
            // Removing the entry closes its file description and releases the flock.
            open.remove(&self.path);
        }
    }
}

static OPEN_BUNDLES: std::sync::LazyLock<std::sync::Mutex<std::collections::HashMap<String, OpenBundle>>> =
    std::sync::LazyLock::new(|| std::sync::Mutex::new(std::collections::HashMap::new()));

fn lock_bundle_mode(dir: &str, kind: LockKind) -> Result<BundleLock, String> {
    use std::os::unix::io::AsRawFd;
    let path = qdir::absolute_path(dir);
    let mut open = OPEN_BUNDLES.lock().unwrap_or_else(std::sync::PoisonError::into_inner);
    if let Some(entry) = open.get_mut(&path) {
        if kind == LockKind::Shared || entry.kind == LockKind::Exclusive {
            entry.count += 1;
            return Ok(BundleLock { path });
        }
        // Upgrade an existing shared in-process lock to exclusive.
        if let Some(file) = entry._file.as_ref() {
            // SAFETY: fd is a valid open file for the life of `file`.
            if unsafe { libc::flock(file.as_raw_fd(), libc::LOCK_EX | libc::LOCK_NB) } != 0 {
                return Err("This recording is open in another Reel window.".into());
            }
        }
        entry.kind = LockKind::Exclusive;
        entry.count += 1;
        return Ok(BundleLock { path });
    }
    let lock_path = qdir::file_path(&path, OPEN_LOCK_NAME);
    let file = match std::fs::OpenOptions::new().create(true).read(true).write(true).open(&lock_path) {
        Ok(file) => {
            // A spawned encoder must never inherit the lock: close it across exec.
            // SAFETY: fd is a valid open file; F_SETFD takes an int.
            unsafe { libc::fcntl(file.as_raw_fd(), libc::F_SETFD, libc::FD_CLOEXEC) };
            // A child forked a moment ago may still hold the inherited description until it
            // execs, so a first EWOULDBLOCK is retried briefly. A real second editor or reader
            // keeps the lock and is reported busy.
            let flag = if kind == LockKind::Exclusive { libc::LOCK_EX } else { libc::LOCK_SH };
            let deadline = std::time::Instant::now() + std::time::Duration::from_millis(200);
            loop {
                // SAFETY: fd is a valid open file for the life of `file`; flock takes no
                // pointers.
                if unsafe { libc::flock(file.as_raw_fd(), flag | libc::LOCK_NB) } == 0 {
                    break Some(file);
                }
                let error = std::io::Error::last_os_error();
                if error.raw_os_error() != Some(libc::EWOULDBLOCK) {
                    break None;
                }
                if std::time::Instant::now() >= deadline {
                    return Err("This recording is open in another Reel window.".into());
                }
                std::thread::sleep(std::time::Duration::from_millis(2));
            }
        }
        Err(_) => None,
    };
    open.insert(path.clone(), OpenBundle { count: 1, kind, _file: file });
    Ok(BundleLock { path })
}

/// Takes the bundle's exclusive open lock for the editor or a destructive
/// change. `Err` means another process already holds it. A bundle whose lock
/// file cannot be created still opens (the editor just cannot protect it from
/// the panel).
pub fn lock_bundle(dir: &str) -> Result<BundleLock, String> {
    lock_bundle_mode(dir, LockKind::Exclusive)
}

/// Takes a shared open lock for a live reader such as export or probe. Shared
/// locks coexist with each other and exclude the exclusive editor/change lock.
pub fn lock_bundle_shared(dir: &str) -> Result<BundleLock, String> {
    lock_bundle_mode(dir, LockKind::Shared)
}

/// The project a bundle without `project.json` starts with: [`Project::defaults`], the camera
/// on when there is one, and its rotation, flip, shape, corner radius, size, and corner as
/// `capture.json`'s `camera` recorded them.
pub fn new_project(name: &str, source_duration: f64, has_camera: bool, camera_capture: &Object) -> Project {
    let mut project = Project::defaults(name, source_duration);
    project.camera.enabled = has_camera;
    let rotation = camera_capture.value("rotation").to_int(0);
    if [0, 90, 180, 270].contains(&rotation) {
        project.camera.rotation = rotation;
    }
    project.camera.flip_horizontal = camera_capture.value("flipHorizontal").to_bool(false);
    let shape = camera_capture.value("shape").to_string_or("round");
    if ["round", "square", "rectangle"].contains(&shape.as_str()) {
        project.camera.shape = shape;
    }
    project.camera.radius = camera_capture.value("radius").to_double(16.0);
    let size = camera_capture.value("size").to_double(0.25);
    if (0.1..=0.5).contains(&size) {
        project.camera.size = size;
    }
    let position = camera_capture.value("position").to_string_or("bottom-right");
    if ["top-left", "top-right", "bottom-left", "bottom-right"].contains(&position.as_str()) {
        project.camera.position = position;
    }
    project
}

/// A new project starts from the output preset the recorder froze into
/// `capture.json`: the same frame rate, the chosen size, and the export
/// quality. Older takes without those keys keep the source frame rate and
/// size, and map their capture level onto the editor's three presets.
pub(crate) fn apply_capture_export_defaults(project: &mut Project, capture: &Object, source_height: i32, source_fps: f64) {
    project.export_settings.format = "mp4".into();
    project.export_settings.fps = export_fps(capture, source_fps);
    project.export_settings.height = export_height(capture, source_height);
    project.export_settings.quality = export_quality(capture);
}

/// Neutralizes the automatic effects for a project made from a raw-mode take. The render is the
/// bare capture with the shared synthetic cursor and any recorded or generated zooms: no
/// background or theme canvas, frame, camera bubble, click ring, click sound, or keystroke
/// pills. Zoom segments are preserved; every editor panel can add the removed layers back later,
/// and the shared cursor style still applies.
pub fn apply_raw_capture_defaults(project: &mut Project) {
    project.cursor.click_effect = "none".into();
    project.cursor.click_sound = "none".into();
    project.keystrokes.enabled = false;
    project.background.type_ = "none".into();
    project.camera.enabled = false;
}

/// The take's frame rate, falling back to the source when an older bundle did
/// not record one. The dialog only offers 30, 60, and 120.
fn export_fps(capture: &Object, source_fps: f64) -> i32 {
    let stored = capture.value("fps").to_int(0);
    if [30, 60, 120].contains(&stored) {
        return stored;
    }
    let rounded = source_fps.round() as i32;
    [30, 60, 120]
        .into_iter()
        .min_by_key(|value| (value - rounded).abs())
        .unwrap_or(60)
}

/// The shared resolution choice: `0x0` and a missing key mean the source
/// height, and a cap such as `1920x1080` means 1080.
fn export_height(capture: &Object, source_height: i32) -> i32 {
    let source = if source_height > 0 { source_height } else { 1080 };
    let resolution = capture.value("resolution").to_string_or("");
    let resolution = resolution.trim().to_ascii_lowercase();
    if resolution.is_empty() || resolution == "0x0" {
        return source;
    }
    resolution
        .split_once('x')
        .and_then(|(_, height)| height.parse::<i32>().ok())
        .filter(|height| *height > 0)
        .unwrap_or(source)
}

/// The editor's export preset. An explicit `exportQuality` wins; otherwise the
/// panel's six capture levels map onto web, social, and studio.
fn export_quality(capture: &Object) -> String {
    let explicit = capture.value("exportQuality").to_string_or("").to_ascii_lowercase();
    match explicit.as_str() {
        "web" | "web-low" | "web-high" => "web",
        "social" | "high" => "social",
        "studio" | "best" | "very_high" => "studio",
        _ => match capture.value("quality").to_string_or("").to_ascii_lowercase().as_str() {
            "very_low" | "low" | "medium" => "web",
            "ultra" => "studio",
            _ => "social",
        },
    }
    .to_owned()
}

/// The `capture.json` format version the recorder writes and this editor reads.
pub const CAPTURE_VERSION: i64 = 1;

/// Warns when `capture.json` names a version this editor was not written for. A missing
/// version is an older bundle and reads as version 1; every field this reader consumes is
/// additive, so a newer bundle is still opened.
pub fn capture_version_warning(capture: &Object) -> Option<String> {
    let version = capture.value("version");
    if version.is_undefined() || version.is_null() {
        return None;
    }
    let found = version.to_integer(CAPTURE_VERSION);
    (found != CAPTURE_VERSION).then(|| {
        format!(
            "capture.json version {} does not match the supported version {}; opening the bundle anyway",
            found, CAPTURE_VERSION
        )
    })
}

/// The camera's start relative to the screen's, from `capture.json`'s `first_frame_us` and its
/// `camera.first_frame_us` (`toVariant().toLongLong()`); 0 unless both are positive.
pub fn camera_offset(capture: &Object) -> f64 {
    let screen_first = capture.value("first_frame_us").to_variant_long_long();
    let camera_first = capture.value("camera").to_object().value("first_frame_us").to_variant_long_long();
    if screen_first > 0 && camera_first > 0 {
        camera_first.wrapping_sub(screen_first) as f64 / 1_000_000.0
    } else {
        0.0
    }
}

/// `Editor::loadBundle`, with the bundle path made absolute as the constructor made it. The
/// error is `m_error` as the C++ left it (empty when ffprobe could not run).
pub fn load_bundle(bundle_path: &str, probes: &Probes) -> Result<Bundle, String> {
    let bundle_path = qdir::absolute_path(bundle_path);
    let project_path = qdir::file_path(&bundle_path, "project.json");
    let video_path = qdir::file_path(&bundle_path, "screen.mp4");
    let camera_video_path = qdir::file_path(&bundle_path, "camera.mp4");
    if !FileInfo::new(bundle_path.as_str()).is_dir() {
        return Err(qstring::arg("Bundle does not exist: %1", &bundle_path));
    }
    // Each probe is an ffprobe of its own (30 ms or more): the camera's runs beside the screen's.
    let has_camera_file = FileInfo::new(camera_video_path.as_str()).is_file();
    let (info, camera_probe) = std::thread::scope(|scope| {
        let camera = has_camera_file.then(|| scope.spawn(|| (probes.media)(&camera_video_path)));
        let info = (probes.media)(&video_path);
        (info, camera.map(|probe| probe.join().unwrap_or_else(|_| Err(String::new()))))
    });
    let info = info?;
    if info.width <= 0 {
        return Err(String::new());
    }
    let mut recording = Recording {
        bundle_path: bundle_path.clone(),
        source_width: info.width,
        source_height: info.height,
        source_duration: info.duration,
        fps: if info.fps > 0.0 { info.fps } else { 60.0 },
        capture_fps: if info.fps > 0.0 { info.fps } else { 60.0 },
        has_audio: info.audio,
        ..Recording::default()
    };
    let mut capture_root = Object::new();
    if let Some(bytes) = read_if_openable(&qdir::file_path(&bundle_path, "capture.json")) {
        capture_root = qjson::object_from_json(&bytes).unwrap_or_default();
        if let Some(warning) = capture_version_warning(&capture_root) {
            qlog::warning(&warning);
        }
        let scale = capture_root.value("scale").to_double(1.0);
        if scale > 0.0 {
            recording.capture_scale = scale;
        }
        // The take's own frame rate caps the export dialog and seeds its
        // default. Older bundles without it keep the probed media rate.
        let recorded_fps = capture_root.value("fps").to_int(0);
        if recorded_fps > 0 {
            recording.capture_fps = f64::from(recorded_fps);
        }
        let audio = capture_root.value("audio").to_object();
        recording.has_desktop_audio = info.audio && audio.value("desktop").to_bool(false);
        recording.has_microphone_audio = info.audio && audio.value("mic").to_bool(false);
    }
    let camera_capture = capture_root.value("camera").to_object();
    if let Some(camera_probe) = camera_probe {
        if let Ok(camera) = camera_probe {
            if camera.width > 0 {
                recording.camera = Some(CameraRecording {
                    width: camera.width,
                    height: camera.height,
                    fps: camera.fps,
                    duration: camera.duration,
                    offset: camera_offset(&capture_root),
                });
            }
        }
    }
    let raw_capture = capture_root.value("raw").to_bool(false);
    let capture_cursor = captured_cursor(&capture_root);
    let new = !FileInfo::new(project_path.as_str()).is_file();
    let mut project = if new {
        let mut project = new_project(
            &bundle_project_name(&bundle_path),
            recording.source_duration,
            recording.camera.is_some(),
            &camera_capture,
        );
        apply_capture_export_defaults(&mut project, &capture_root, recording.source_height, recording.capture_fps);
        if raw_capture {
            apply_raw_capture_defaults(&mut project);
        }
        project
    } else {
        let (project, result) = Project::load(&project_path);
        result?;
        project
    };
    if project.clips.iter().all(Clip::is_media) {
        project.clips.insert(
            0,
            Clip { id: "c1".into(), in_: 0.0, out: recording.source_duration, speed: 1.0, ..Clip::default() },
        );
    }
    // A missing inserted video keeps its clip; it shows as missing and blocks export.
    let mut inserts = HashMap::new();
    for clip in &project.clips {
        if clip.is_media() && !inserts.contains_key(&clip.media) {
            let info = (probes.video)(&qdir::file_path(&bundle_path, &clip.media)).unwrap_or_default();
            inserts.insert(clip.media.clone(), info);
        }
    }
    project.audio.desktop = project.audio.desktop && recording.has_desktop_audio;
    project.audio.mic = project.audio.mic && recording.has_microphone_audio;
    let input = InputLog::load_bundle(&bundle_path, recording.source_duration)?;
    // Manual zoom magnifies the compositor, so the capture already shows it and
    // input.jsonl's points are in that magnified frame. Generating the editor's
    // click zooms on top would zoom twice for the same take.
    let manual_zoom = capture_root.value("manual_zoom").to_bool(false);
    // Bundles written before the panel's Auto zoom choice was recorded start
    // with automatic zooms, as they always did.
    let auto_zoom = capture_root.value("auto_zoom").to_bool(true);
    if new && !manual_zoom && auto_zoom {
        let clicks: Vec<zoom_timeline::ZoomClick> = input
            .click_downs(true)
            .iter()
            .map(|click| zoom_timeline::ZoomClick { time: click.time, x: click.position.x, y: click.position.y })
            .collect();
        project.zooms = zoom_timeline::generate_click_zooms(
            &clicks,
            f64::from(recording.source_width),
            f64::from(recording.source_height),
        );
    }
    Ok(Bundle { recording, project, input, inserts, new_project: new, raw_capture, capture_cursor })
}

/// What `importInsert` brought into the bundle (`Editor::ImportedInsert`): the clip's media
/// path and the video's facts, or why not.
#[derive(Clone, Debug, Default, PartialEq)]
pub struct ImportedInsert {
    pub path: String,
    pub info: VideoInfo,
    pub error: String,
}

/// `[^A-Za-z0-9 _.-]` replaced by `_`, one per character, as Editor.cpp's QRegularExpression
/// does it.
pub(crate) fn replace_unsafe_name_characters(name: &str) -> String {
    name.chars()
        .map(|c| if c.is_ascii_alphanumeric() || matches!(c, ' ' | '_' | '.' | '-') { c } else { '_' })
        .collect()
}

/// `QFileInfo(a) == QFileInfo(b)` for two paths: false if either is empty, true if they are the
/// same text or have the same canonical path.
fn same_file_info(a: &str, b: &str) -> bool {
    if a.is_empty() || b.is_empty() {
        return false;
    }
    a == b || FileInfo::new(a).canonical_file_path() == FileInfo::new(b).canonical_file_path()
}

/// `importInsert` (off the GUI thread in the C++): probes a video and brings it into the
/// bundle's `media/` directory under a free name made from its own (unsafe characters as `_`,
/// leading dots dropped, "clip" if nothing is left, the suffix lower-cased, then `-2`, `-3`...),
/// copied through a hidden `.part` file. A video already in this bundle's `media/` is used where
/// it is.
pub fn import_insert(source: &str, bundle_path: &str, probe_video: &dyn Fn(&str) -> Result<VideoInfo, String>) -> ImportedInsert {
    let mut result = ImportedInsert::default();
    match probe_video(source) {
        Ok(info) => result.info = info,
        Err(error) => {
            result.error = error;
            return result;
        }
    }
    if !result.info.is_valid() {
        return result;
    }
    let media = qdir::file_path(bundle_path, "media");
    let file = FileInfo::new(source);
    let media_exists = qdir::dir_exists(&media);
    if media_exists
        && same_file_info(&file.canonical_path(), &FileInfo::new(media.as_str()).canonical_file_path())
        && !sanitized_media_path(&format!("media/{}", file.file_name())).is_empty()
    {
        result.path = format!("media/{}", file.file_name());
        return result;
    }
    if !media_exists && !qdir::mkpath(&media) {
        result.error = qstring::arg("Could not create %1", &media);
        return result;
    }
    let mut base = replace_unsafe_name_characters(&file.complete_base_name());
    base = base.trim_start_matches('.').to_owned();
    if base.is_empty() {
        base = "clip".into();
    }
    let suffix = file.suffix();
    let suffix = if suffix.is_empty() { String::new() } else { format!(".{}", qstring::to_lower(&suffix)) };
    let mut name = format!("{base}{suffix}");
    // `base` holds no '%', so the C++'s chained QString::arg is plain formatting.
    let mut n: i32 = 2;
    while qdir::dir_contains(&media, &name) {
        name = format!("{base}-{n}{suffix}");
        n = n.wrapping_add(1);
    }
    let partial = qdir::file_path(&media, &format!(".{name}.part"));
    if let Err(error) = clone_or_copy(source, &partial) {
        result.error = error;
        return result;
    }
    if !rename_no_replace(&partial, &qdir::file_path(&media, &name)) {
        let _ = std::fs::remove_file(&partial);
        result.error = qstring::arg("Could not add %1 to the recording", &name);
        return result;
    }
    result.path = format!("media/{name}");
    result
}

fn c_path(path: &str) -> Option<CString> {
    CString::new(path.as_bytes()).ok()
}

/// `cloneOrCopy`: a reflink (`FICLONE`) shares the original's blocks until either file changes,
/// instant and free on btrfs and xfs; elsewhere the file is copied with `QFile::copy`.
pub fn clone_or_copy(from: &str, to: &str) -> Result<(), String> {
    if let (Some(source_path), Some(target_path)) = (c_path(from), c_path(to)) {
        // SAFETY: plain system calls on paths we own; every descriptor opened here is closed.
        unsafe {
            let source = libc::open(source_path.as_ptr(), libc::O_RDONLY | libc::O_CLOEXEC);
            if source >= 0 {
                let target = libc::open(
                    target_path.as_ptr(),
                    libc::O_WRONLY | libc::O_CREAT | libc::O_TRUNC | libc::O_CLOEXEC,
                    0o644 as libc::c_uint,
                );
                let cloned = target >= 0 && libc::ioctl(target, FICLONE as _, source) == 0;
                if target >= 0 {
                    libc::close(target);
                }
                libc::close(source);
                if cloned {
                    return Ok(());
                }
            }
        }
    }
    let _ = std::fs::remove_file(to);
    if qfile_copy(from, to) {
        return Ok(());
    }
    Err(qstring::arg("Could not copy %1 into the recording", &FileInfo::new(from).file_name()))
}

/// `FICLONE`, `_IOW(0x94, 9, int)`, the same on x86_64 and aarch64.
const FICLONE: libc::c_ulong = 0x4004_9409;

/// `QFile::rename(from, to)` within one directory: never replaces an existing `to` (Qt refuses
/// with "Destination file exists"), using `renameat2(RENAME_NOREPLACE)` and, where the file
/// system does not support it, a hard link and unlink, as `QFileSystemEngine::renameFile` does.
/// Qt's copy-and-delete fallback for renames across file systems is not needed here.
pub(crate) fn rename_no_replace(from: &str, to: &str) -> bool {
    let (Some(source), Some(target)) = (c_path(from), c_path(to)) else { return false };
    // "Source file does not exist" and "Destination file exists" (both follow symlinks).
    if !FileInfo::new(from).exists() || FileInfo::new(to).exists() {
        return false;
    }
    // SAFETY: system calls on NUL-terminated paths.
    unsafe {
        if libc::renameat2(libc::AT_FDCWD, source.as_ptr(), libc::AT_FDCWD, target.as_ptr(), libc::RENAME_NOREPLACE) == 0 {
            return true;
        }
        if std::io::Error::last_os_error().raw_os_error() != Some(libc::EINVAL) {
            return false;
        }
        if libc::link(source.as_ptr(), target.as_ptr()) == 0 {
            if libc::unlink(source.as_ptr()) == 0 {
                return true;
            }
            libc::unlink(target.as_ptr());
            return false;
        }
        let link_error = std::io::Error::last_os_error().raw_os_error().unwrap_or(0);
        if [libc::EACCES, libc::EEXIST, libc::ENAMETOOLONG, libc::ENOENT, libc::ENOTDIR, libc::EROFS, libc::EXDEV]
            .contains(&link_error)
        {
            return false;
        }
        libc::rename(source.as_ptr(), target.as_ptr()) == 0
    }
}

/// `QFile::copy(from, to)` on Linux: refuses an existing `to`, copies into a temporary file in
/// `to`'s directory (a reflink where possible), syncs it, renames it into place without
/// replacing anything, and gives `to` the source's permissions as `QFile::setPermissions` sets
/// them. Qt's further fallback to a temporary file in `QDir::tempPath()` is left out.
pub(crate) fn qfile_copy(from: &str, to: &str) -> bool {
    use std::io::{Read, Write};
    use std::os::unix::io::{AsRawFd, FromRawFd};
    if FileInfo::new(to).exists() {
        return false;
    }
    let Ok(mut source) = qfile::open_read(from) else { return false };
    let template = format!("{}/qt_temp.XXXXXX", FileInfo::new(to).path());
    let Ok(template) = CString::new(template) else { return false };
    let mut template = template.into_bytes_with_nul();
    // SAFETY: mkstemp fills in the template it is given, which is NUL-terminated.
    let fd = unsafe { libc::mkstemp(template.as_mut_ptr().cast()) };
    if fd < 0 {
        return false;
    }
    template.pop();
    let temporary = String::from_utf8_lossy(&template).into_owned();
    // SAFETY: mkstemp returned a fresh descriptor that nothing else owns.
    let mut out = unsafe { std::fs::File::from_raw_fd(fd) };
    let size = source.metadata().map_or(0, |m| m.len());
    // SAFETY: an ioctl between two open descriptors.
    let cloned = unsafe { libc::ioctl(out.as_raw_fd(), FICLONE as _, source.as_raw_fd()) } == 0;
    let mut ok = cloned;
    if !cloned {
        let mut total: u64 = 0;
        let mut block = [0u8; 4096];
        ok = true;
        loop {
            match source.read(&mut block) {
                Ok(0) => break,
                Ok(n) => {
                    if out.write_all(&block[..n]).is_err() {
                        ok = false;
                        break;
                    }
                    total += n as u64;
                }
                Err(_) => break,
            }
        }
        ok = ok && total == size;
    }
    if ok {
        let _ = out.sync_data();
        drop(out);
        ok = rename_no_replace(&temporary, to);
    } else {
        drop(out);
    }
    if !ok {
        let _ = std::fs::remove_file(&temporary);
        return false;
    }
    let mode = FileInfo::new(from).permissions_mode();
    if let Some(path) = c_path(to) {
        // SAFETY: chmod on a NUL-terminated path.
        unsafe { libc::chmod(path.as_ptr(), mode as libc::mode_t) };
    }
    true
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::compat::qdir::tests::TempDir;
    use std::os::unix::fs::PermissionsExt;

    #[test]
    fn fraction_reads_rates() {
        assert_eq!(fraction("30/1"), 30.0);
        assert_eq!(fraction("30000/1001"), 30000.0 / 1001.0);
        assert_eq!(fraction("25"), 25.0);
        // A zero denominator reads the whole text, which is no number.
        assert_eq!(fraction("0/0"), 0.0);
        assert_eq!(fraction("1/2/3"), 0.0);
        assert_eq!(fraction(""), 0.0);
        assert_eq!(fraction(" 60 / 2 "), 30.0);
    }

    #[test]
    fn probe_output_is_read_like_editor_cpp() {
        let json = br#"{"streams":[{"codec_type":"audio"},{"codec_type":"video","width":0,"height":5},
            {"codec_type":"video","width":320,"height":180,"r_frame_rate":"30/1"},
            {"codec_type":"video","width":640,"height":360,"r_frame_rate":"60/1"}],
            "format":{"duration":"2.000000"}}"#;
        let info = parse_probe(json).unwrap();
        assert_eq!(info, MediaInfo { width: 320, height: 180, duration: 2.0, fps: 30.0, audio: true });
        // No frame rate: 0, which loadBundle turns into 60.
        let info = parse_probe(br#"{"streams":[{"codec_type":"video","width":2,"height":2}],"format":{"duration":"1"}}"#).unwrap();
        assert_eq!(info.fps, 0.0);
        for bad in [&b"not json"[..], br#"{"streams":[{"codec_type":"video","width":2,"height":2}]}"#,
                    br#"{"streams":[],"format":{"duration":"3"}}"#,
                    br#"{"streams":[{"codec_type":"video","width":2,"height":2}],"format":{"duration":3}}"#] {
            assert_eq!(parse_probe(bad).unwrap_err(), "screen.mp4 has invalid metadata");
        }
        // Qt reads "nan" as a number, and a NaN duration is not <= 0.
        assert!(parse_probe(br#"{"streams":[{"codec_type":"video","width":2,"height":2}],"format":{"duration":"nan"}}"#)
            .unwrap()
            .duration
            .is_nan());
    }

    #[test]
    fn aspect_ratio_follows_the_project() {
        let mut project = Project::defaults("x", 1.0);
        assert_eq!(aspect_ratio(&project, 1920, 1080), 1920.0 / 1080.0);
        project.crop.width = 0.5;
        assert_eq!(aspect_ratio(&project, 1920, 1080), 960.0 / 1080.0);
        assert_eq!(aspect_ratio(&project, 100, 0), 50.0);
        for (aspect, ratio) in [("16:9", 16.0 / 9.0), ("1:1", 1.0), ("4:3", 4.0 / 3.0), ("9:16", 9.0 / 16.0), ("3:4", 0.75), ("4:5", 0.8)] {
            project.aspect = aspect.into();
            assert_eq!(aspect_ratio(&project, 1, 1), ratio);
        }
    }

    #[test]
    fn capture_versions_warn_only_when_unsupported() {
        let parse = |json: &[u8]| qjson::object_from_json(json).unwrap();
        assert!(capture_version_warning(&parse(br#"{"fps":60}"#)).is_none());
        assert!(capture_version_warning(&parse(br#"{"version":null}"#)).is_none());
        assert!(capture_version_warning(&parse(br#"{"version":1}"#)).is_none());
        let old = capture_version_warning(&parse(br#"{"version":0}"#)).expect("old version warns");
        assert!(old.contains("version 0") && old.contains("supported version 1"), "{old}");
        let new = capture_version_warning(&parse(br#"{"version":2}"#)).expect("new version warns");
        assert!(new.contains("version 2") && new.contains("opening the bundle anyway"), "{new}");
    }

    #[test]
    fn a_recorder_capture_sets_the_camera_bubble_style() {
        // The same fixture the recorder's Go test writes against: one contract,
        // checked from both sides.
        let bytes = std::fs::read("../../tests/fixtures/recorder/capture.json").expect("recorder fixture");
        let capture = qjson::object_from_json(&bytes).expect("capture.json");
        let camera = capture.value("camera").to_object();
        let project = new_project("Take", 4.0, true, &camera);
        assert!(project.camera.enabled);
        assert_eq!(project.camera.position, "bottom-right");
        assert!((project.camera.size - 0.3375).abs() < 1e-9);
        assert_eq!(project.camera.shape, "square");
        assert_eq!(project.camera.radius, 22.0);
        assert_eq!(project.camera.rotation, 90);
        assert!(project.camera.flip_horizontal);

        let plain = qjson::object_from_json(br#"{"shape":"round"}"#).unwrap();
        let project = new_project("Take", 4.0, true, &plain);
        assert_eq!(project.camera.position, "bottom-right");
        assert!((project.camera.size - 0.25).abs() < 1e-9);
        let outside = qjson::object_from_json(br#"{"size":9,"position":"middle"}"#).unwrap();
        let project = new_project("Take", 4.0, true, &outside);
        assert_eq!(project.camera.position, "bottom-right");
        assert!((project.camera.size - 0.25).abs() < 1e-9);
    }

    #[test]
    fn a_read_only_bundle_still_opens() {
        use std::os::unix::fs::PermissionsExt;
        let dir = std::env::temp_dir().join(format!(
            "reel-read-only-lock-{}-{}",
            std::process::id(),
            std::time::SystemTime::now().duration_since(std::time::UNIX_EPOCH).unwrap().as_nanos()
        ));
        std::fs::create_dir_all(&dir).unwrap();
        std::fs::set_permissions(&dir, std::fs::Permissions::from_mode(0o555)).unwrap();
        let path = dir.to_str().unwrap();
        let locked = lock_bundle(path);
        let _ = std::fs::set_permissions(&dir, std::fs::Permissions::from_mode(0o755));
        let _ = std::fs::remove_dir_all(&dir);
        if let Err(error) = locked {
            panic!("a read-only bundle was treated as busy: {error}");
        }
    }

    #[test]
    fn an_open_bundle_is_locked_against_a_second_editor() {
        let dir = std::env::temp_dir().join(format!(
            "reel-open-lock-{}-{}",
            std::process::id(),
            std::time::SystemTime::now().duration_since(std::time::UNIX_EPOCH).unwrap().as_nanos()
        ));
        std::fs::create_dir_all(&dir).unwrap();
        let path = dir.to_str().unwrap();
        // A lock held outside this process's registry is a second editor.
        let raw = std::fs::OpenOptions::new()
            .create(true)
            .read(true)
            .write(true)
            .open(qdir::file_path(path, OPEN_LOCK_NAME))
            .unwrap();
        use std::os::unix::io::AsRawFd;
        assert_eq!(unsafe { libc::flock(raw.as_raw_fd(), libc::LOCK_EX) }, 0);
        assert!(lock_bundle(path).is_err(), "a second editor took the lock");
        unsafe { libc::flock(raw.as_raw_fd(), libc::LOCK_UN) };
        drop(raw);
        // Two opens in one process share the lock; the last drop releases it.
        let first = lock_bundle(path).expect("first lock");
        let second = lock_bundle(path).expect("reentrant lock");
        drop(first);
        drop(second);
        drop(lock_bundle(path).expect("relock"));
        let _ = std::fs::remove_dir_all(&dir);
    }

    #[test]
    fn shared_readers_and_exclusive_changes_exclude_each_other() {
        use std::os::unix::io::AsRawFd;
        let dir = std::env::temp_dir().join(format!(
            "reel-shared-lock-{}-{}",
            std::process::id(),
            std::time::SystemTime::now().duration_since(std::time::UNIX_EPOCH).unwrap().as_nanos()
        ));
        std::fs::create_dir_all(&dir).unwrap();
        let path = dir.to_str().unwrap();
        let lock_path = qdir::file_path(path, OPEN_LOCK_NAME);
        // An editor holding the exclusive lock excludes a shared reader.
        let raw = std::fs::OpenOptions::new().create(true).read(true).write(true).open(&lock_path).unwrap();
        assert_eq!(unsafe { libc::flock(raw.as_raw_fd(), libc::LOCK_EX) }, 0);
        assert!(lock_bundle_shared(path).is_err(), "a shared reader took an editor's exclusive lock");
        unsafe { libc::flock(raw.as_raw_fd(), libc::LOCK_UN) };
        // A shared reader excludes the exclusive editor/destructive lock.
        assert_eq!(unsafe { libc::flock(raw.as_raw_fd(), libc::LOCK_SH) }, 0);
        assert!(lock_bundle(path).is_err(), "the exclusive lock was taken while a reader held it");
        unsafe { libc::flock(raw.as_raw_fd(), libc::LOCK_UN) };
        drop(raw);
        // Two shared guards in this process share their lock.
        let first = lock_bundle_shared(path).expect("first reader lock");
        let second = lock_bundle_shared(path).expect("second reader lock");
        drop(first);
        drop(second);
        let _ = std::fs::remove_dir_all(&dir);
    }

    #[test]
    fn bundle_names_and_camera_capture() {
        assert_eq!(bundle_project_name("/x/editor.reel"), "editor");
        assert_eq!(bundle_project_name("/x/legacy.omarecord"), "legacy");
        assert_eq!(bundle_project_name("/x/legacy.omareel"), "legacy");
        assert_eq!(bundle_project_name("/x/plain"), "plain");
        assert_eq!(bundle_project_name("/x/.reel"), "");

        let capture = qjson::object_from_json(br#"{"rotation":270,"flipHorizontal":true,"shape":"square","radius":4}"#).unwrap();
        let project = new_project("n", 3.0, true, &capture);
        assert!(project.camera.enabled);
        assert_eq!(project.camera.rotation, 270);
        assert!(project.camera.flip_horizontal);
        assert_eq!(project.camera.shape, "square");
        assert_eq!(project.camera.radius, 4.0);
        assert_eq!(project.clips[0].out, 3.0);
        let capture = qjson::object_from_json(br#"{"rotation":45,"shape":"blob"}"#).unwrap();
        let project = new_project("n", 3.0, false, &capture);
        assert_eq!((project.camera.rotation, project.camera.shape.as_str(), project.camera.radius), (0, "round", 16.0));

        let both = qjson::object_from_json(br#"{"first_frame_us":1000000,"camera":{"first_frame_us":1250000}}"#).unwrap();
        assert_eq!(camera_offset(&both), 0.25);
        let strings = qjson::object_from_json(br#"{"first_frame_us":"2000000","camera":{"first_frame_us":1500000.4}}"#).unwrap();
        assert_eq!(camera_offset(&strings), -0.5);
        let missing = qjson::object_from_json(br#"{"first_frame_us":1000000}"#).unwrap();
        assert_eq!(camera_offset(&missing), 0.0);
    }

    fn fixed_probe(info: VideoInfo) -> impl Fn(&str) -> Result<VideoInfo, String> {
        move |_path: &str| Ok(info)
    }

    fn video() -> VideoInfo {
        VideoInfo { width: 320, height: 240, duration: 0.7, fps: 30.0, audio: false }
    }

    #[test]
    fn imports_copy_under_free_names() {
        let dir = TempDir::new("editor-import");
        let bundle = dir.join("b.reel");
        std::fs::create_dir_all(&bundle).unwrap();
        let demo = dir.join("My Demo.MP4");
        std::fs::write(&demo, b"video bytes").unwrap();
        std::fs::set_permissions(&demo, std::fs::Permissions::from_mode(0o640)).unwrap();

        let first = import_insert(&demo, &bundle, &fixed_probe(video()));
        assert_eq!(first, ImportedInsert { path: "media/My Demo.mp4".into(), info: video(), error: String::new() });
        let copied = format!("{bundle}/media/My Demo.mp4");
        assert_eq!(std::fs::read(&copied).unwrap(), b"video bytes");
        let second = import_insert(&demo, &bundle, &fixed_probe(video()));
        assert_eq!(second.path, "media/My Demo-2.mp4");
        // Nothing is left behind but the two copies.
        let mut names: Vec<String> =
            std::fs::read_dir(format!("{bundle}/media")).unwrap().map(|e| e.unwrap().file_name().into_string().unwrap()).collect();
        names.sort();
        assert_eq!(names, ["My Demo-2.mp4", "My Demo.mp4"]);

        // A video already in the bundle's media/ is used where it is.
        let again = import_insert(&copied, &bundle, &fixed_probe(video()));
        assert_eq!(again.path, "media/My Demo.mp4");

        // Unsafe characters, leading dots and an empty name.
        let odd = dir.join("..wé!rd.Name.WebM");
        std::fs::write(&odd, b"x").unwrap();
        assert_eq!(import_insert(&odd, &bundle, &fixed_probe(video())).path, "media/w__rd.Name.webm");
        let hidden = dir.join(".hidden");
        std::fs::write(&hidden, b"x").unwrap();
        assert_eq!(import_insert(&hidden, &bundle, &fixed_probe(video())).path, "media/clip.hidden");

        // Probe errors pass through; a video that probes as invalid gives no error and no path.
        let failed = import_insert(&demo, &bundle, &|_: &str| Err("notes.txt is not a video".to_owned()));
        assert_eq!(failed, ImportedInsert { error: "notes.txt is not a video".into(), ..ImportedInsert::default() });
        let invalid = import_insert(&demo, &bundle, &fixed_probe(VideoInfo::default()));
        assert_eq!(invalid, ImportedInsert::default());
    }

    #[test]
    fn import_reports_what_it_could_not_do() {
        let dir = TempDir::new("editor-import-errors");
        let bundle = dir.join("b.reel");
        std::fs::create_dir_all(&bundle).unwrap();
        // media/ can't be made where a file stands.
        std::fs::write(format!("{bundle}/media"), b"").unwrap();
        let demo = dir.join("demo.mp4");
        std::fs::write(&demo, b"x").unwrap();
        let result = import_insert(&demo, &bundle, &fixed_probe(video()));
        assert_eq!(result.error, format!("Could not create {bundle}/media"));
        std::fs::remove_file(format!("{bundle}/media")).unwrap();
        // A source that can't be read can't be copied.
        let gone = dir.join("gone.mp4");
        let result = import_insert(&gone, &bundle, &fixed_probe(video()));
        assert_eq!(result.error, "Could not copy gone.mp4 into the recording");
    }

    #[test]
    fn copies_keep_the_source_permissions_and_never_replace() {
        let dir = TempDir::new("editor-copy");
        let from = dir.join("from");
        std::fs::write(&from, vec![7u8; 10_000]).unwrap();
        std::fs::set_permissions(&from, std::fs::Permissions::from_mode(0o640)).unwrap();
        let to = dir.join("to");
        assert!(qfile_copy(&from, &to));
        assert_eq!(std::fs::read(&to).unwrap(), vec![7u8; 10_000]);
        // The temporary file was 0600; the copy takes the source's mode.
        assert_eq!(std::fs::metadata(&to).unwrap().permissions().mode() & 0o7777, 0o640);
        assert!(!qfile_copy(&from, &to));
        assert!(clone_or_copy(&from, &to).is_ok());
        assert_eq!(std::fs::read(&to).unwrap().len(), 10_000);

        std::fs::write(dir.join("empty"), b"").unwrap();
        std::fs::write(dir.join("src"), b"x").unwrap();
        // Qt refuses to rename onto an existing file, even an empty one.
        assert!(!rename_no_replace(&dir.join("src"), &dir.join("empty")));
        assert!(rename_no_replace(&dir.join("src"), &dir.join("moved")));
        assert!(!rename_no_replace(&dir.join("src"), &dir.join("again")));
    }
}
