# Copyright 2027 Contextual, Inc. https://agentrq.com
# This notice may not be modified or removed.
# SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

"""Copies what a failed browser test left (screenshots, trace, the server's
log) to a folder that anyone may read, without the tokens in it.

    python3 qa_artifacts.py <test-results> <server.log> <out>

A token is known by its name or its form: add a new kind to FORMS. A picture
cannot be searched, so a test whose page got or showed a token loses its pictures.
"""

import io
import json
import os
import re
import shutil
import sys
import zipfile
from pathlib import Path
from urllib.parse import quote, quote_plus, unquote_to_bytes

GONE = b"[removed]"
# What the run made up for itself, given to it in the environment.
RUN_SECRETS = ("QA_ROOT_TOKEN", "AGENTRQ_AUTH_JWT_SECRET", "AGENTRQ_SECRETS_ENCRYPTION_KEY")

VALUE = rb"[\w.~+/=%-]{8,}"
NAMED = rb"[\w.-]*(?:token|secret|password|signature|ticket|(?:api|license|encryption|private|access)[_-]?key)"
FORMS = [
    # ?agentrq_hook_token=... in a link or a form, and what a sign-in hands over there.
    re.compile(rb"(?i)(?:^|[?&\"]|\\u0026|&amp;|%3F|%26)(?:" + NAMED + rb"|code|state|sig)(?:=|%3D)([^&\"'`\\\s<>]{8,})"),
    re.compile(rb"(?i)\bBearer\s+(" + VALUE + rb")"),
    re.compile(rb"(eyJ[\w-]{8,}\.[\w-]+\.[\w-]+)"),
    re.compile(rb"(-----BEGIN [A-Z ]*PRIVATE KEY-----.*?-----END [A-Z ]*PRIVATE KEY-----)", re.S),
    # A machine's enrolment code, in the server's alphabet for it (controller/machine/credentials.go).
    re.compile(rb"(?<![\w+-])([2-9A-HJKMNP-TV-Z]{4}-[2-9A-HJKMNP-TV-Z]{4})(?![\w-])"),
]
# "webhookSecret":"...", then the same inside a string of JSON, where the quotes are escaped.
JSON_VALUES = [
    re.compile(rb'(?i)"(?P<name>' + NAMED + rb')"\s*:\s*"(?P<value>(?:[^"\\]|\\.){8,2000})"'),
    re.compile(rb'(?i)(\\+)"(?P<name>' + NAMED + rb')\1"\s*:\s*\1"(?P<value>(?:(?!(?<!\\)\1").){8,2000})(?<!\\)\1"'),
]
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
    found = {m for form in FORMS for m in form.findall(data)}
    for m in (m for form in JSON_VALUES for m in form.finditer(data)):
        # Only a person's password or secret has spaces; elsewhere it is a sentence.
        if not re.search(rb"\s", m["value"]) or m["name"].lower().endswith((b"password", b"secret")):
            found.add(m["value"])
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
    # A bracket of the text around a link may stand at a token's end.
    found |= {m[0] for f in found if is_secret(f) and (m := re.match(VALUE, f))}
    return {w for f in found if is_secret(f) for w in written(f) if is_secret(w)}


def unescaped(value):
    try:
        return json.loads(b'"' + value + b'"').encode()
    except ValueError:
        return value


def escaped(value):
    return json.dumps(value.decode(errors="replace"), ensure_ascii=False)[1:-1].encode()


def written(secret):
    """The ways a secret may be written: plain, encoded in a link or a form, and escaped in JSON, once or twice."""
    plain = {secret, unescaped(secret), unescaped(unescaped(secret)), unquote_to_bytes(secret)}
    ways = plain | {encode(p, safe="").encode() for p in plain for encode in (quote, quote_plus)}
    ways |= {escaped(w) for w in ways}
    ways |= {escaped(w) for w in ways}
    # The server's JSON writes these three as codes.
    return ways | {w.replace(b"&", b"\\u0026").replace(b"<", b"\\u003c").replace(b">", b"\\u003e") for w in ways}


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


def gets(trace, own):
    """Whether a page got or sent a token other than the run's own: a picture may show it just after
    the last snapshot. What the test asks for by itself never reaches a page."""
    with zipfile.ZipFile(trace) as z:
        calls = [json.loads(line)["snapshot"] for n in z.namelist() if n.endswith(".network") for line in z.read(n).splitlines()]
        files = {by_test: {part.get("_file") for c in calls if ("_apiRequestRef" in c) == by_test
                           for part in (c.get("request", {}).get("postData") or {}, c.get("response", {}).get("content") or {})} for by_test in (True, False)}
        bodies = (z.read(n) for n in z.namelist() if n.startswith("resources/") and n not in files[True] - files[False])
        return any(secrets_in(b) - own for b in bodies if not is_picture(b))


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
            # The film shows moments that no snapshot of the page holds.
            if name.startswith("screencast/") or part.startswith(PACKED) or (is_picture(part) and not pictures):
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

    own = {w for k in known if len(k) >= 8 for w in written(k.encode())}
    secrets = set(own)
    for f in [f for fs in files.values() for f in fs] + logs:
        for part in parts(f):
            if not is_picture(part):
                secrets |= secrets_in(part)

    bare = []
    for test, its in files.items():
        shown = any(holds(f.read_bytes(), secrets) for f in its if f.suffix == ".md") or any(gets(f, own) for f in its if f.suffix == ".zip") or any(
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
        print(f"{name}: its page got or showed a token, so its pictures are left out")
