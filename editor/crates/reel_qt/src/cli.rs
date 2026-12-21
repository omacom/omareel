//! Command-line entry points C++ calls.

use std::io::Write;

#[cxx_qt::bridge]
pub mod ffi {
    unsafe extern "C++" {
        include!("QtShims.h");
        include!("cxx-qt-lib/qstring.h");
        type QString = cxx_qt_lib::QString;
        /// `qWarning().noquote() << message`.
        #[namespace = "Reel::Shims"]
        fn warning(message: &QString);
    }

    #[namespace = "reel::cli"]
    extern "Rust" {
        /// Prints the help (to stdout) or a usage error (to stderr) and returns the exit status.
        fn usage(error: &str) -> i32;
        /// `reel probe <bundle>` for an absolute bundle path: prints the summary and returns
        /// the exit status.
        fn probe(bundle: &str) -> i32;
        /// Sends the Rust code's Qt-style warnings through Qt's message handler, as the C++'s
        /// qWarning went; main() calls it first.
        #[cxx_name = "installMessageHandler"]
        fn install_message_handler();
        /// Starts opening `bundle` for `reel edit` (its ffprobe runs, the project and the
        /// input log) on a thread, before Qt starts; the Editor takes the document.
        #[cxx_name = "preloadEditor"]
        fn preload_editor(bundle: &str);
        /// Starts the theme's fc-match and hyprctl runs on threads, for a window to come.
        #[cxx_name = "prefetchTheme"]
        fn prefetch_theme();
        /// Merges the legacy default recordings folders on the editor's first use.
        #[cxx_name = "migrateLegacyRecordings"]
        fn migrate_legacy_recordings();
        /// Resolves a bundle path that migration moved into the current recordings folder.
        #[cxx_name = "resolveLegacyPath"]
        fn resolve_legacy_path(path: &str) -> QString;
    }
}

fn migrate_legacy_recordings() {
    reel_core::legacy_recordings::merge_legacy_recordings();
}

fn resolve_legacy_path(path: &str) -> cxx_qt_lib::QString {
    cxx_qt_lib::QString::from(&reel_core::legacy_recordings::resolve_recordings_path(path))
}

fn preload_editor(bundle: &str) {
    use reel_core::editor::{Document, Probes};
    Document::preload(bundle, Probes::new(std::sync::Arc::new(reel_core::media_probe::probe_video)));
}

fn prefetch_theme() {
    reel_core::theme::prefetch();
}

fn install_message_handler() {
    reel_core::compat::qlog::set_warning_handler(|message| {
        ffi::warning(&cxx_qt_lib::QString::from(message));
    });
}

fn usage(error: &str) -> i32 {
    let text = reel_core::cli::usage_text(error);
    if error.is_empty() {
        let _ = std::io::stdout().lock().write_all(text.as_bytes());
    } else {
        let _ = std::io::stderr().lock().write_all(text.as_bytes());
    }
    reel_core::cli::usage_status(error)
}

fn probe(bundle: &str) -> i32 {
    match reel_core::probe::run(bundle) {
        Ok(summary) => {
            let mut out = std::io::stdout().lock();
            let _ = out.write_all(summary.as_bytes());
            let _ = out.flush();
            0
        }
        Err(error) => usage(&error),
    }
}
