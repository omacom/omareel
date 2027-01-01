//! The object behind the empty editor window: it hands a chosen bundle to a
//! fresh editor process and opens the recordings folder. Recording belongs to
//! the Reel panel; this window only opens bundles.

use core::pin::Pin;
use cxx_qt_lib::QString;
use reel_core::compat::qdir::{self, FileInfo};
use std::process::{Command, Stdio};

#[cxx_qt::bridge]
pub mod qobject {
    unsafe extern "C++" {
        include!("cxx-qt-lib/qstring.h");
        type QString = cxx_qt_lib::QString;
    }

    #[namespace = "Reel"]
    #[auto_cxx_name]
    extern "RustQt" {
        #[qobject]
        type Launcher = super::LauncherRust;

        #[qinvokable]
        fn open_bundle(self: Pin<&mut Launcher>, path: &QString);
        #[qinvokable]
        fn show_recordings_folder(self: Pin<&mut Launcher>);

        #[qsignal]
        fn quit_requested(self: Pin<&mut Launcher>);
        #[qsignal]
        fn error_occurred(self: Pin<&mut Launcher>, message: QString);
    }
}

/// The launcher is stateless; CXX-Qt owns one per window.
#[derive(Default)]
pub struct LauncherRust;

impl qobject::Launcher {
    /// Starts the editor on `path` and closes this window. The new process owns
    /// the bundle; this one is only a chooser.
    fn open_bundle(mut self: Pin<&mut Self>, value: &QString) {
        let text = value.to_string();
        let text = text.strip_prefix("file://").unwrap_or(&text);
        let path = qdir::absolute_path(text);
        if !FileInfo::new(path.clone()).is_dir()
            || !FileInfo::new(qdir::file_path(&path, "screen.mp4")).is_file()
        {
            self.as_mut().error_occurred(QString::from("Choose a .reel recording directory"));
            return;
        }
        let Ok(executable) = std::env::current_exe() else {
            self.as_mut().error_occurred(QString::from("Could not find the Reel editor"));
            return;
        };
        let launched = Command::new(executable)
            .arg("edit")
            .arg(&path)
            .stdin(Stdio::null())
            .stdout(Stdio::null())
            .stderr(Stdio::null())
            .spawn();
        if launched.is_err() {
            self.as_mut().error_occurred(QString::from("Could not launch the Reel editor"));
            return;
        }
        self.quit_requested();
    }

    fn show_recordings_folder(self: Pin<&mut Self>) {
        let path = reel_core::omarchy_paths::recordings_directory();
        qdir::mkpath(&path);
        let _ = Command::new("xdg-open")
            .arg(&path)
            .stdin(Stdio::null())
            .stdout(Stdio::null())
            .stderr(Stdio::null())
            .spawn();
    }
}
