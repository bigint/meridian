//! Watch paths: which of a repository's files a push must change for a
//! repository service to deploy, so a push to a monorepo deploys only the
//! services it touches.
//!
//! The patterns are gitignore's, in part: `*` and `?` match within one
//! path segment, `**` any number of segments; a pattern with no slash, or
//! only a trailing one, matches at any depth, one with another slash from
//! the repository's root; a pattern that matches a directory matches
//! everything in it; and `!` before a pattern excludes what it matches.
//! The last pattern a file matches decides. What gitignore has beyond that,
//! `#` comments, `\` escapes and `[…]` character classes, is refused
//! ([`unsupported`]) rather than read as something else.

use super::Settings;

/// What gitignore syntax a watch path uses that watch paths don't have, if
/// any.
pub(super) fn unsupported(pattern: &str) -> Option<&'static str> {
    if pattern.starts_with('#') {
        Some("can't start with #: watch paths have no comments")
    } else if pattern.contains('\\') {
        Some("can't use \\: watch paths have no escapes")
    } else if pattern.contains(['[', ']']) {
        Some("can't use [ or ]: watch paths have no character classes")
    } else {
        None
    }
}

impl Settings {
    /// The patterns a push must change a file of to deploy: the watch
    /// paths; else everything under the root directory, the build's
    /// context and all a build sees; empty when every push deploys.
    pub fn watch_patterns(&self) -> Vec<String> {
        if !self.watch_paths.is_empty() {
            return self.watch_paths.clone();
        }
        let mut dir: Vec<&str> = Vec::new();
        for part in self.source.root_dir.iter().flat_map(|dir| dir.split('/')) {
            match part {
                "" | "." => {}
                ".." => {
                    dir.pop();
                }
                part => dir.push(part),
            }
        }
        if dir.is_empty() {
            Vec::new()
        } else {
            vec![format!("/{}", dir.join("/"))]
        }
    }
}

/// Whether a push that changed `files`, paths from the repository's root,
/// changed one `patterns` watch.
pub fn watches(patterns: &[String], files: &[String]) -> bool {
    let patterns: Vec<Pattern> = patterns.iter().map(|p| Pattern::new(p)).collect();
    files.iter().any(|file| {
        let path: Vec<&str> = file.split('/').filter(|s| !s.is_empty()).collect();
        patterns
            .iter()
            .rev()
            .find(|pattern| pattern.matches(&path))
            .is_some_and(|pattern| !pattern.negated)
    })
}

/// One pattern, split into segments.
struct Pattern<'a> {
    negated: bool,
    segments: Vec<&'a str>,
}

impl<'a> Pattern<'a> {
    fn new(raw: &'a str) -> Self {
        let raw = raw.trim();
        let (negated, raw) = match raw.strip_prefix('!') {
            Some(rest) => (true, rest),
            None => (false, raw),
        };
        let anchored = raw.trim_end_matches('/').contains('/');
        let mut segments: Vec<&str> = Vec::new();
        if !anchored {
            segments.push("**");
        }
        for part in raw.split('/').filter(|s| !s.is_empty() && *s != ".") {
            // Runs of `**` match what one does.
            if part == "**" && segments.last() == Some(&"**") {
                continue;
            }
            segments.push(part);
        }
        Self { negated, segments }
    }

    /// Whether the pattern matches `path`, or a directory it is in.
    fn matches(&self, path: &[&str]) -> bool {
        !self.segments.is_empty() && (1..=path.len()).any(|end| glob(&self.segments, &path[..end]))
    }
}

/// Whether the pattern's segments match the path's, `**` matching any
/// number of them.
fn glob(pattern: &[&str], path: &[&str]) -> bool {
    match pattern.split_first() {
        None => path.is_empty(),
        Some((&"**", rest)) => (0..=path.len()).any(|skip| glob(rest, &path[skip..])),
        Some((first, rest)) => path
            .split_first()
            .is_some_and(|(name, path)| segment(first, name) && glob(rest, path)),
    }
}

/// Whether one segment's pattern, with `*` and `?`, matches `name`.
fn segment(pattern: &str, name: &str) -> bool {
    let (p, n): (Vec<char>, Vec<char>) = (pattern.chars().collect(), name.chars().collect());
    let (mut pi, mut ni) = (0, 0);
    // Where the last `*` was, and how much of the name it had taken.
    let mut star: Option<(usize, usize)> = None;
    while ni < n.len() {
        match p.get(pi) {
            Some('*') => {
                star = Some((pi, ni));
                pi += 1;
            }
            Some(&c) if c == '?' || c == n[ni] => {
                pi += 1;
                ni += 1;
            }
            _ => match star {
                Some((at, taken)) => {
                    pi = at + 1;
                    ni = taken + 1;
                    star = Some((at, taken + 1));
                }
                None => return false,
            },
        }
    }
    p[pi..].iter().all(|&c| c == '*')
}
