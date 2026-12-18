// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.

//! Files in and out: the tools speak base64, and nobody running this should
//! have to.

use std::path::{Path, PathBuf};

use base64::Engine as _;
use base64::engine::general_purpose::STANDARD;
use base64::engine::{DecodePaddingMode, GeneralPurpose, GeneralPurposeConfig};
use serde::Serialize;

use crate::error::{Error, Result};

/// Extension → media type: what actually gets attached to a task. Anything
/// else travels as `application/octet-stream`, which is correct, just
/// unspecific.
const MIME_TYPES: &[(&str, &str)] = &[
    ("aac", "audio/aac"),
    ("bmp", "image/bmp"),
    ("csv", "text/csv"),
    ("flac", "audio/flac"),
    ("gif", "image/gif"),
    ("gz", "application/gzip"),
    ("htm", "text/html"),
    ("html", "text/html"),
    ("ics", "text/calendar"),
    ("jpeg", "image/jpeg"),
    ("jpg", "image/jpeg"),
    ("js", "text/javascript"),
    ("json", "application/json"),
    ("log", "text/plain"),
    ("m4a", "audio/mp4"),
    ("md", "text/markdown"),
    ("mp3", "audio/mpeg"),
    ("mp4", "video/mp4"),
    ("ogg", "audio/ogg"),
    ("opus", "audio/ogg"),
    ("pdf", "application/pdf"),
    ("png", "image/png"),
    ("svg", "image/svg+xml"),
    ("tar", "application/x-tar"),
    ("txt", "text/plain"),
    ("wav", "audio/wav"),
    ("webm", "video/webm"),
    ("webp", "image/webp"),
    ("xml", "application/xml"),
    ("yaml", "application/yaml"),
    ("yml", "application/yaml"),
    ("zip", "application/zip"),
];

/// The media type a file name implies.
pub fn mime_type_for(filename: &str) -> &'static str {
    Path::new(filename)
        .extension()
        .and_then(|ext| ext.to_str())
        .map(str::to_ascii_lowercase)
        .and_then(|ext| MIME_TYPES.iter().find(|(known, _)| *known == ext))
        .map_or("application/octet-stream", |(_, mime)| mime)
}

/// A file as the workspace tools take it.
#[derive(Debug, Clone, PartialEq, Eq, Serialize)]
#[serde(rename_all = "camelCase")]
pub struct Attachment {
    /// A placeholder: the server mints the real id, but the field is part of
    /// the schema, so it is sent.
    pub id: String,
    /// The file's own name.
    pub filename: String,
    /// What [`mime_type_for`] says it is.
    pub mime_type: String,
    /// The content, base64.
    pub data: String,
}

/// Read a file from disk into an [`Attachment`].
pub fn read_attachment(path: &str) -> Result<Attachment> {
    let file = Path::new(path);
    let info = std::fs::metadata(file)
        .map_err(|_| Error::usage(format!("cannot attach {path}: no such file")))?;
    if info.is_dir() {
        return Err(Error::usage(format!(
            "cannot attach {path}: it is a directory"
        )));
    }
    let bytes =
        std::fs::read(file).map_err(|err| Error::usage(format!("cannot read {path}: {err}")))?;
    let filename = base_name(path).unwrap_or("attachment").to_owned();
    Ok(Attachment {
        id: format!("upload-{filename}"),
        mime_type: mime_type_for(&filename).to_owned(),
        data: STANDARD.encode(bytes),
        filename,
    })
}

/// The workspace server refuses a request body over 4 MiB, with HTTP 413.
pub const MAX_REQUEST_BYTES: usize = 4 << 20;

/// Room kept for the JSON-RPC envelope, the tool's name and the ids.
const ENVELOPE_BYTES: usize = 16 << 10;

#[expect(clippy::cast_precision_loss, reason = "a size shown to one decimal")]
fn mib(bytes: usize) -> String {
    format!("{:.1} MiB", bytes as f64 / f64::from(1 << 20))
}

/// The bytes `value` takes as JSON.
pub fn json_len(value: &impl Serialize) -> usize {
    serde_json::to_vec(value).map_or(0, |json| json.len())
}

/// Split attachments into groups that each fit one request beside
/// `reserved` bytes of other payload, in order.
///
/// Base64 grows a file by a third, so a file over about 3 MiB fits no request:
/// it is refused here, by name, rather than sent to come back a bare 413.
pub fn batch_attachments(
    attachments: Vec<Attachment>,
    reserved: usize,
) -> Result<Vec<Vec<Attachment>>> {
    batch_within(attachments, reserved, MAX_REQUEST_BYTES)
}

fn batch_within(
    attachments: Vec<Attachment>,
    reserved: usize,
    limit: usize,
) -> Result<Vec<Vec<Attachment>>> {
    let room = limit.saturating_sub(ENVELOPE_BYTES + reserved);
    let mut batches = Vec::new();
    let mut current: Vec<Attachment> = Vec::new();
    let mut used = 0;
    for attachment in attachments {
        let size = json_len(&attachment);
        if size > room {
            let raw = STANDARD
                .decode(&attachment.data)
                .map_or(0, |bytes| bytes.len());
            return Err(Error::usage(format!(
                "cannot attach {}: {} is {} once base64-encoded, over the workspace server's {} request limit; \
                 compress it (gzip) or split it",
                attachment.filename,
                mib(raw),
                mib(size),
                mib(limit)
            )));
        }
        if !current.is_empty() && used + size > room {
            batches.push(std::mem::take(&mut current));
            used = 0;
        }
        used += size;
        current.push(attachment);
    }
    if !current.is_empty() {
        batches.push(current);
    }
    Ok(batches)
}

/// The last part of a path, `/` and `\` both separating; `None` when empty.
pub fn base_name(name: &str) -> Option<&str> {
    let last = name.rsplit(['/', '\\']).next().unwrap_or_default();
    (!last.is_empty() && last != "." && last != "..").then_some(last)
}

/// Where a downloaded file goes.
///
/// No `--out`: the temp directory, so a download never lands somewhere
/// surprising. An `--out` that is a directory, or ends in a separator, keeps
/// the file's own name; anything else is the path to write, so
/// `--out ./report.pdf` renames.
pub fn resolve_output_path(filename: &str, out: Option<&str>, cwd: &Path, temp: &Path) -> PathBuf {
    let safe_name = base_name(filename).unwrap_or("attachment");
    let Some(out) = out.filter(|out| !out.is_empty()) else {
        return temp.join(safe_name);
    };
    let target = crate::paths::absolute(cwd, Path::new(out));
    if out.ends_with(['/', '\\']) || target.is_dir() {
        target.join(safe_name)
    } else {
        target
    }
}

/// Write `content` to `path`, creating its directory; returns the bytes written.
pub fn write_file(path: &Path, content: &[u8]) -> Result<usize> {
    let written = path
        .parent()
        .map_or(Ok(()), std::fs::create_dir_all)
        .and_then(|()| std::fs::write(path, content));
    written.map_err(|err| Error::usage(format!("cannot write {}: {err}", path.display())))?;
    Ok(content.len())
}

/// Decode base64 the way Node's `Buffer.from(text, 'base64')` read it:
/// URL-safe letters taken as their standard twins, anything outside the
/// alphabet skipped, padding optional, and a dangling last letter ignored.
pub fn decode_base64(text: &str) -> Vec<u8> {
    let mut compact: String = text
        .chars()
        .map(|c| match c {
            '-' => '+',
            '_' => '/',
            other => other,
        })
        .filter(|c| c.is_ascii_alphanumeric() || matches!(c, '+' | '/'))
        .collect();
    if compact.len() % 4 == 1 {
        compact.pop();
    }
    LENIENT.decode(compact).unwrap_or_default()
}

const LENIENT: GeneralPurpose = GeneralPurpose::new(
    &base64::alphabet::STANDARD,
    GeneralPurposeConfig::new()
        .with_decode_padding_mode(DecodePaddingMode::Indifferent)
        .with_decode_allow_trailing_bits(true),
);

#[cfg(test)]
mod tests {
    use super::*;

    fn attachment(name: &str, data_len: usize) -> Attachment {
        Attachment {
            id: format!("upload-{name}"),
            filename: name.into(),
            mime_type: "text/plain".into(),
            data: "A".repeat(data_len),
        }
    }

    #[test]
    fn names_media_types_by_extension() {
        assert_eq!(mime_type_for("a.PNG"), "image/png");
        assert_eq!(mime_type_for("notes.md"), "text/markdown");
        assert_eq!(mime_type_for("archive.tar.gz"), "application/gzip");
        assert_eq!(mime_type_for("Makefile"), "application/octet-stream");
        assert_eq!(mime_type_for("x.unknown"), "application/octet-stream");
    }

    #[test]
    fn reads_a_file_into_an_attachment_or_explains_why_not() {
        let dir = tempfile::tempdir().unwrap();
        let path = dir.path().join("hello.txt");
        std::fs::write(&path, "hi").unwrap();
        let read = read_attachment(path.to_str().unwrap()).unwrap();
        assert_eq!(
            read,
            Attachment {
                id: "upload-hello.txt".into(),
                filename: "hello.txt".into(),
                mime_type: "text/plain".into(),
                data: "aGk=".into()
            }
        );
        assert_eq!(
            read_attachment("/no/such/file.txt")
                .unwrap_err()
                .to_string(),
            "cannot attach /no/such/file.txt: no such file"
        );
        let shown = dir.path().to_str().unwrap();
        assert_eq!(
            read_attachment(shown).unwrap_err().to_string(),
            format!("cannot attach {shown}: it is a directory")
        );
    }

    #[cfg(unix)]
    #[test]
    fn an_unreadable_file_is_named() {
        use std::os::unix::fs::PermissionsExt;
        let dir = tempfile::tempdir().unwrap();
        let path = dir.path().join("secret.txt");
        std::fs::write(&path, "x").unwrap();
        std::fs::set_permissions(&path, std::fs::Permissions::from_mode(0o000)).unwrap();
        // As root nothing is unreadable, and then it is simply read.
        let readable = std::fs::read(&path).is_ok();
        let read = read_attachment(path.to_str().unwrap());
        assert!(read.map_or_else(
            |err| err.to_string().starts_with("cannot read "),
            |_| readable
        ));
    }

    #[test]
    fn batches_by_size_in_order_and_refuses_what_never_fits() {
        let limit = ENVELOPE_BYTES + 400;
        let batches = batch_within(
            vec![
                attachment("a", 100),
                attachment("b", 100),
                attachment("c", 100),
            ],
            0,
            limit,
        )
        .unwrap();
        let names: Vec<Vec<&str>> = batches
            .iter()
            .map(|b| b.iter().map(|a| a.filename.as_str()).collect())
            .collect();
        assert_eq!(names, [vec!["a", "b"], vec!["c"]]);
        assert_eq!(
            batch_within(Vec::new(), 0, limit).unwrap(),
            [] as [Vec<Attachment>; 0]
        );
        let err = batch_within(vec![attachment("big.bin", 1000)], 0, limit)
            .unwrap_err()
            .to_string();
        assert!(
            err.starts_with("cannot attach big.bin: 0.0 MiB is 0.0 MiB once base64-encoded"),
            "{err}"
        );
        assert!(err.ends_with("compress it (gzip) or split it"), "{err}");
        assert_eq!(
            batch_attachments(vec![attachment("a", 4)], 0)
                .unwrap()
                .len(),
            1
        );
        let undecodable = Attachment {
            data: "!".repeat(1000),
            ..attachment("x", 0)
        };
        assert!(batch_within(vec![undecodable], 0, limit).is_err());
    }

    #[test]
    fn resolves_where_a_download_goes() {
        let dir = tempfile::tempdir().unwrap();
        let cwd = dir.path();
        let temp = Path::new("/tmp-dir");
        assert_eq!(
            resolve_output_path("../../etc/passwd", None, cwd, temp),
            temp.join("passwd")
        );
        assert_eq!(
            resolve_output_path("", Some(""), cwd, temp),
            temp.join("attachment")
        );
        assert_eq!(
            resolve_output_path("..", None, cwd, temp),
            temp.join("attachment")
        );
        assert_eq!(
            resolve_output_path("a.png", Some("out/"), cwd, temp),
            cwd.join("out/a.png")
        );
        assert_eq!(
            resolve_output_path("a.png", Some("report.png"), cwd, temp),
            cwd.join("report.png")
        );
        std::fs::create_dir(cwd.join("existing")).unwrap();
        assert_eq!(
            resolve_output_path("a.png", Some("existing"), cwd, temp),
            cwd.join("existing/a.png")
        );
        assert_eq!(
            resolve_output_path("a.png", Some("/abs/b.png"), cwd, temp),
            // Taken as it is: on Windows, on the working directory's drive.
            crate::paths::absolute(cwd, Path::new("/abs/b.png"))
        );
    }

    #[test]
    fn writes_files_creating_directories() {
        let dir = tempfile::tempdir().unwrap();
        let path = dir.path().join("x/y/z.txt");
        assert_eq!(write_file(&path, b"abc").unwrap(), 3);
        assert_eq!(std::fs::read(&path).unwrap(), b"abc");
        let blocked = dir.path().join("x/y/z.txt/inner");
        let err = write_file(&blocked, b"a").unwrap_err().to_string();
        assert!(err.starts_with("cannot write "), "{err}");
        assert!(
            write_file(Path::new(""), b"")
                .unwrap_err()
                .to_string()
                .starts_with("cannot write")
        );
    }

    #[test]
    fn decodes_base64_leniently() {
        assert_eq!(decode_base64("aGk="), b"hi");
        assert_eq!(decode_base64(" aG\nk= "), b"hi");
        assert_eq!(decode_base64("aGk"), b"hi");
        assert_eq!(decode_base64("-_8"), vec![0xfb, 0xff]);
        assert_eq!(decode_base64("aGkx\u{0}"), b"hi1");
        assert_eq!(decode_base64("aGkxY"), b"hi1");
        assert_eq!(decode_base64(""), b"");
    }

    #[test]
    fn base_names_split_on_either_separator() {
        assert_eq!(base_name("a/b\\c.txt"), Some("c.txt"));
        assert_eq!(base_name("dir/"), None);
        assert_eq!(base_name("."), None);
    }
}
