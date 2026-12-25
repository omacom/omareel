//! Command-line text shared by every command.

/// The help text `reel help` prints, and the tail of every usage error.
pub const USAGE: &str = "usage: reel [command]\n\n\
commands:\n\
\x20 edit <bundle.reel>\n\
\x20     Open a recording bundle in the editor.\n\
\x20 export <bundle> -o <file.mp4|file.gif> [options]\n\
\x20     Export with --fps N, --width W, --quality LEVEL, --gif-fps N,\n\
\x20     --gif-width W, or --timing.\n\
\x20 probe <bundle>\n\
\x20     Print a JSON summary of a recording bundle.\n\
\x20 help\n\
\x20     Show this help.\n\n\
`reel edit` without a bundle opens the empty editor window.\n\
Recording belongs to the Reel panel and the root `reel start` command.\n";

/// What `usage` prints: the help alone, or an error line before it.
pub fn usage_text(error: &str) -> String {
    if error.is_empty() { USAGE.to_owned() } else { format!("reel: {error}\n{USAGE}") }
}

/// Exit status for a usage message: 0 for help, 2 for a usage error.
pub fn usage_status(error: &str) -> i32 {
    if error.is_empty() { 0 } else { 2 }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn error_comes_first_and_sets_the_status() {
        assert!(usage_text("").starts_with("usage: reel [command]\n\ncommands:\n  edit "));
        assert_eq!(usage_text("probe requires a bundle").lines().next(), Some("reel: probe requires a bundle"));
        assert_eq!((usage_status(""), usage_status("x")), (0, 2));
    }
}
