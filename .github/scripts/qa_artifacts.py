# Copyright 2026 Contextual, Inc. https://agentrq.com
# This notice may not be modified or removed.
# SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

"""Copies what a failed browser test left (screenshots, trace, the server's
log) to a folder that anyone may read, without the tokens in it.

    python3 qa_artifacts.py <test-results> <server.log> <out>

A trace holds every request, cookie and page of its test. The tokens are found
first, by the names they go under and by their form, and then taken out
wherever they stand. A picture cannot be searched: a test whose page showed a
token as text loses its pictures, and keeps the trace's snapshots of the page.
What was written is searched again at the end, and one token left in it fails
the run with nothing to upload. A new kind of token must be added to FORMS.
"""

import io
import json
import os
import re
import shutil
import sys
import zipfile
from pathlib import Path
from urllib.parse import quote, unquote_to_bytes

GONE = b"[removed]"
# What the run made up for itself, given to it in the environment.
RUN_SECRETS = ("QA_ROOT_TOKEN", "AGENTRQ_AUTH_JWT_SECRET", "AGENTRQ_SECRETS_ENCRYPTION_KEY")

VALUE = rb"[\w.~+/=%-]{8,}"
NAMED = rb"[\w.-]*(?:token|secret|password|signature|ticket|(?:api|license|encryption|private|access)[_-]?key)"
FORMS = [
    # ?agentrq_hook_token=... and what a sign-in hands over in a link.
    re.compile(rb"(?i)(?:[?&]|\\u0026|&amp;|%3F|%26)(?:" + NAMED + rb"|code|state|sig)(?:=|%3D)([^&\"'`\\\s<>]{8,})"),
    re.compile(rb"(?i)\bBearer\s+(" + VALUE + rb")"),
    re.compile(rb"(eyJ[\w-]{8,}\.[\w-]+\.[\w-]+)"),
    re.compile(rb"(-----BEGIN [A-Z ]*PRIVATE KEY-----.*?-----END [A-Z ]*PRIVATE KEY-----)", re.S),
    # A machine's enrolment code, in the server's alphabet for it (controller/machine/credentials.go).
    re.compile(rb"(?<![\w+-])([2-9A-HJKMNP-TV-Z]{4}-[2-9A-HJKMNP-TV-Z]{4})(?![\w-])"),
]
# "webhookSecret":"...", also inside a string of JSON, where the quotes are escaped.
JSON_VALUE = re.compile(rb'(?i)(\\*)"' + NAMED + rb'\1"\s*:\s*\1"((?:(?!\1")[^\s]){8,2000})\1"')
HEADER = re.compile(rb'(?i)"name":"(cookie|set-cookie|authorization|proxy-authorization|mcp-session-id|x-[\w-]*(?:token|key))","value":"((?:[^"\\]|\\.)*)"')
COOKIE = re.compile(rb"(?:^|;\s*)[^=;\s]+=([^;]{8,})")
FIELD = re.compile(r"(?i)token|secret|password|key")
PICTURES = (b"\x89PNG", b"\xff\xd8\xff", b"RIFF", b"GIF8", b"%PDF")
# Packed content cannot be searched either, and no test needs it to be read.
PACKED = (b"\x1f\x8b", b"PK\x03\x04", b"\x28\xb5\x2f\xfd")


def is_secret(value):
    """Whether a value found where a token stands can be one: not a mask of dots, a test's 00000000, code, or an address."""
    letters = value.decode(errors="replace").replace("\\u2022", "\u2022")
    return len(value) >= 8 and len(set(letters)) > 2 and GONE not in value and b"${" not in value and not value.lower().startswith((b"http://", b"https://"))


def secrets_in(data):
    """The tokens that stand in data."""
    found = {m for form in FORMS for m in form.findall(data)} | {value for _, value in JSON_VALUE.findall(data)}
    for name, value in HEADER.findall(data):
        if name.lower() == b"cookie":
            found.update(COOKIE.findall(value))
        elif name.lower() == b"set-cookie":
            # Its other parts, such as Path and Expires, are no secret.
            found.update(COOKIE.findall(value.split(b";")[0]))
        else:
            found.update(re.findall(VALUE, value))
    for page in snapshots(data):
        found.update(v.encode() for v in secret_fields(page))
    # A token may be written encoded in a link and plain elsewhere, or end before a bracket of the text around it.
    found = {f for f in found if is_secret(f)}
    found |= {m[0] for f in found if (m := re.match(VALUE, f))}
    found |= {unquote_to_bytes(f) for f in found} | {quote(f, safe="").encode() for f in found if len(f) < 2000}
    return {f for f in found if is_secret(f)}


def places(secret):
    """Where a secret stands. One of digits only is not looked for inside a longer number."""
    word = re.escape(secret)
    return re.compile(rb"(?<![\d.])" + word + rb"(?![\d.])" if secret.isdigit() else word)


def without(data, secrets):
    """data with each header that carries a token emptied, and every secret taken out."""
    data = HEADER.sub(lambda m: b'"name":"' + m[1] + b'","value":"' + GONE + b'"', data)
    # The longest first: one may be a part of another.
    for s in sorted(secrets, key=len, reverse=True):
        data = places(s).sub(GONE, data)
    return data


def holds(data, secrets):
    return any(places(s).search(data) for s in secrets)


def snapshots(trace):
    """The page snapshots of a trace."""
    for line in trace.splitlines() if b'"frame-snapshot"' in trace else ():
        if line.startswith(b'{"type":"frame-snapshot"') or line.startswith(b'{"type": "frame-snapshot"'):
            yield json.loads(line)["snapshot"]["html"]


def secret_fields(node):
    """What the fields for a token hold: one made in the page may never have been sent."""
    if isinstance(node, list) and node and isinstance(node[0], str):
        attrs = node[1] if len(node) > 1 and isinstance(node[1], dict) else {}
        value = attrs.get("__playwright_value_")
        if value and (attrs.get("type") == "password" or any(FIELD.search(str(attrs.get(k, ""))) for k in ("data-test", "name", "id"))):
            yield str(value)
        for child in node[2:]:
            yield from secret_fields(child)


def texts(node):
    """What a page snapshot draws: its text, and what its fields hold unless dots stand for it."""
    if isinstance(node, str):
        yield node
    elif isinstance(node, list) and node and isinstance(node[0], str):
        attrs = node[1] if len(node) > 1 and isinstance(node[1], dict) else {}
        if node[0] in ("SCRIPT", "STYLE", "HEAD"):
            return
        if str(attrs.get("type", "")).lower() != "password":
            yield str(attrs.get("__playwright_value_", ""))
        for child in node[2:]:
            yield from texts(child)


def draws(trace, secrets):
    """Whether a page of this trace showed one of the secrets."""
    return any(holds("".join(texts(page)).encode(), secrets) for page in snapshots(trace))


def reads(trace):
    """Whether a cleaned trace still opens: each of its lines is JSON."""
    with zipfile.ZipFile(io.BytesIO(trace)) as z:
        for name in z.namelist():
            if name.endswith((".trace", ".network")):
                try:
                    for line in z.read(name).splitlines():
                        json.loads(line)
                except ValueError:
                    return False
    return True


def is_picture(data):
    return data.startswith(PICTURES)


def clean_trace(data, secrets, pictures):
    out = io.BytesIO()
    with zipfile.ZipFile(io.BytesIO(data)) as src, zipfile.ZipFile(out, "w", zipfile.ZIP_DEFLATED) as dst:
        for name in src.namelist():
            part = src.read(name)
            if part.startswith(PACKED) or (is_picture(part) and not pictures):
                continue
            dst.writestr(name, part if is_picture(part) else without(part, secrets))
    return out.getvalue()


def parts(path):
    """The contents of a file, each file of a zip on its own."""
    data = path.read_bytes()
    if path.suffix != ".zip":
        return [data]
    with zipfile.ZipFile(io.BytesIO(data)) as z:
        return [z.read(n) for n in z.namelist()]


def clean(results, log, out, known=()):
    """Writes the failed tests' files and the log to out. Returns the names of the tests that lost their pictures."""
    # A failed test is one that left a trace or its error; the others leave pictures of their own only.
    tests = [d for d in sorted(results.iterdir()) if d.is_dir() and ((d / "trace.zip").exists() or (d / "error-context.md").exists())] if results.is_dir() else []
    files = {t: [f for f in sorted(t.iterdir()) if f.suffix in (".png", ".md", ".zip")] for t in tests}
    logs = [log] if log.is_file() else []

    secrets = {k.encode() for k in known if len(k) >= 8}
    for f in [f for fs in files.values() for f in fs] + logs:
        for part in parts(f):
            if not is_picture(part):
                secrets |= secrets_in(part)

    bare = []
    for test, its in files.items():
        shown = any(holds(f.read_bytes(), secrets) for f in its if f.suffix == ".md") or any(
            draws(p, secrets) for f in its if f.suffix == ".zip" for p in parts(f) if not is_picture(p))
        if shown:
            bare.append(test.name)
        (out / test.name).mkdir(parents=True)
        for f in its:
            data = f.read_bytes()
            if f.suffix == ".zip":
                data = clean_trace(data, secrets, pictures=not shown)
                if not reads(data):
                    raise SystemExit(f"::error::The trace of {test.name} no longer opens: nothing is uploaded")
            elif f.suffix == ".md":
                data = without(data, secrets)
            elif shown:
                continue
            (out / test.name / f.name).write_bytes(data)
    for f in logs:
        out.mkdir(parents=True, exist_ok=True)
        (out / "server.log").write_bytes(without(f.read_bytes(), secrets))

    for f in [f for f in out.rglob("*") if f.is_file()]:
        for part in parts(f):
            if not is_picture(part) and (secrets_in(part) or holds(part, secrets)):
                shutil.rmtree(out)
                raise SystemExit(f"::error::A token is left in {f.relative_to(out)}: nothing is uploaded")
    return bare


if __name__ == "__main__":
    target = Path(sys.argv[3])
    for name in clean(Path(sys.argv[1]), Path(sys.argv[2]), target, [os.environ.get(k, "") for k in RUN_SECRETS]):
        print(f"{name}: its page showed a token, so its pictures are left out")
