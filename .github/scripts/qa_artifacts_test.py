# Copyright 2026 Contextual, Inc. https://agentrq.com
# This notice may not be modified or removed.
# SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import json
import shutil
import tempfile
import unittest
import zipfile
from pathlib import Path
from unittest import mock
from urllib.parse import urlencode

import qa_artifacts as qa

PNG = b"\x89PNG picture"
JWT = "eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxIn0.c2lnbmF0dXJl"
ROOT = "5d23dc20bd387f30dca14550f2aa"
HOOK = "qolr679a"


def snapshot(*body):
    return json.dumps({"type": "frame-snapshot", "snapshot": {"html": ["HTML", {}, ["BODY", {}, *body]]}})


class QaArtifacts(unittest.TestCase):
    def setUp(self):
        folder = tempfile.TemporaryDirectory()
        self.addCleanup(folder.cleanup)
        self.dir = Path(folder.name)
        self.results, self.log, self.out = self.dir / "results", self.dir / "log", self.dir / "out"
        self.log.write_text("started\n")

    def leave(self, test, trace, md="# Test failed"):
        d = self.results / test
        d.mkdir(parents=True)
        (d / "error-context.md").write_text(md)
        (d / "test-failed-1.png").write_bytes(PNG)
        with zipfile.ZipFile(d / "trace.zip", "w") as z:
            for name, data in trace.items():
                z.writestr(name, data)

    def clean(self):
        return qa.clean(self.results, self.log, self.out, [ROOT, ""])

    def left(self, test):
        with zipfile.ZipFile(self.out / test / "trace.zip") as z:
            return {n: z.read(n) for n in z.namelist()}

    def test_tokens_go_wherever_they_stand(self):
        headers = [{"name": "Cookie", "value": f"theme=dark; at={JWT}"}, {"name": "Authorization", "value": "Basic cm9vdDpyb290"}, {"name": "Accept", "value": "text/html"}]
        self.leave("t", {
            "0-trace.network": json.dumps({"snapshot": {"request": {"headers": headers}}}, separators=(",", ":")),
            "resources/a.json": json.dumps({"webhookSecret": "lin_wh_abcdef", "title": "Login fails"}),
            "resources/b.json": json.dumps({"body": json.dumps({"access_token": "abcdefgh1234"})}),
            "resources/c.txt": f"goto /cb?code=auth-code-1&state=s7a7e-abcdef fill {ROOT} then lin_wh_abcdef",
        })
        self.log.write_text(f"GET /mcp?token=mcpToken99 with {ROOT}\n")
        self.assertEqual(self.clean(), ["t"])
        left = self.left("t")
        everything = b"".join(left.values()) + (self.out / "server.log").read_bytes()
        for token in (JWT, "cm9vdDpyb290", "lin_wh_abcdef", "abcdefgh1234", "auth-code-1", "s7a7e-abcdef", "mcpToken99", ROOT):
            self.assertNotIn(token.encode(), everything)
        for kept in (b"text/html", b"Login fails", b"goto /cb?code="):
            self.assertIn(kept, everything)

    def test_a_token_goes_in_every_form_it_is_written_in(self):
        self.leave("t", {
            "resources/a.json": json.dumps({"password": "p@ssw0rd-longer", "ticket": "tick,et!123"}),
            "resources/b.txt": "GET /a?token=ab%2Fcdefghijklmnop%3D (see /b?token=qrstuvwx12) then ab/cdefghijklmnop= and qrstuvwx12, p@ssw0rd-longer, enroll --code 7X4A-XYKR",
        })
        self.clean()
        left = b"".join(self.left("t").values())
        for token in (b"cdefghijklmnop", b"qrstuvwx12", b"p@ssw0rd", b"tick,et", b"7X4A"):
            self.assertNotIn(token, left)

    def test_a_password_goes_whole_whatever_is_in_it(self):
        for password in ('longpassword"SECOND-HALF', 'pa"ssw0rd-long', "back\\slash-SECOND", "one line\nSECOND line", "with spaces SECOND", "a&b<c>SECOND-HALF"):
            with self.subTest(password):
                body = json.dumps({"password": password})
                field = ["INPUT", {"type": "password", "__playwright_value_": password}]
                self.leave("t", {"0-trace.trace": "\n".join([snapshot(field), json.dumps({"fill": password}), json.dumps({"body": body}), json.dumps({"log": json.dumps(body)})]),
                                 "resources/a.json": body, "resources/b.txt": urlencode({"client_secret": password, "x": "1"})})
                self.clean()
                left = b"".join(self.left("t").values())
                self.assertNotIn(b"SECOND", left)
                self.assertNotIn(b"ssw0rd", left)
                shutil.rmtree(self.results), shutil.rmtree(self.out)

    def test_the_first_field_of_a_form_is_read(self):
        self.leave("t", {"resources/a.txt": "consent_token=first-field-1&client_secret=second-field-2", "0-trace.trace": json.dumps({"text": "consent_token=third-field-3&x=1"})})
        self.clean()
        self.assertNotRegex(b"".join(self.left("t").values()), rb"(first|second|third)-field")

    def test_a_token_made_in_the_page_is_found_in_its_field(self):
        made = ["INPUT", {"type": "text", "data-test": "config-prometheus.token", "__playwright_value_": "made-in-the-page"}]
        self.leave("t", {"0-trace.trace": snapshot(made)})
        self.assertEqual(self.clean(), ["t"])
        self.assertNotIn(b"made-in-the-page", self.left("t")["0-trace.trace"])

    def test_what_is_no_token_stays(self):
        lines = [json.dumps({"url": "/in?agentrq_hook_token=00000000", "time": 5.841000000000001}), json.dumps({"url": "/in?token=12345678", "time": 7.123456789}),
                 json.dumps({"clientSecret": "\u2022" * 9, "source": "`/x?token=${encodeURIComponent(t)}`", "range": "U+2C7E-2C7F", "urlWithToken": "https://localhost/mcp"})]
        self.leave("t", {"0-trace.trace": "\n".join(lines)})
        self.clean()
        self.assertEqual(self.left("t")["0-trace.trace"].decode(), "\n".join(lines).replace("token=12345678", "token=[removed]"))

    def test_a_trace_that_no_longer_opens_is_not_uploaded(self):
        self.leave("t", {"0-trace.trace": '{"url":"/in?token=12345678","n":12345678}'})
        with self.assertRaises(SystemExit):
            self.clean()

    def test_pictures_stay_while_no_page_shows_a_token(self):
        field = ["INPUT", {"type": "password", "__playwright_value_": ROOT}]
        self.leave("t", {"0-trace.trace": snapshot(field, "Sign in"), "attachments/1": PNG, "screencast/1.jpeg": b"\xff\xd8\xff film"})
        self.assertEqual(self.clean(), [])
        self.assertTrue((self.out / "t" / "test-failed-1.png").exists())
        self.assertEqual(sorted(self.left("t")), ["0-trace.trace", "attachments/1"], "never the film")

    def test_a_page_that_shows_a_token_loses_its_pictures(self):
        url = f"http://localhost/in/1?agentrq_hook_token={HOOK}"
        self.leave("text", {"0-trace.trace": snapshot(["CODE", {}, url]), "screencast/1.jpeg": b"\xff\xd8\xff film"})
        self.leave("field", {"0-trace.trace": snapshot(["INPUT", {"type": "text", "__playwright_value_": HOOK}])})
        self.leave("at the end", {"0-trace.trace": "{}"}, md=f"- code: {url}")
        self.assertEqual(self.clean(), ["at the end", "field", "text"])
        self.assertEqual(sorted(f.name for f in self.out.rglob("*.png")), [])
        self.assertEqual(list(self.left("text")), ["0-trace.trace"])

    def test_a_token_that_came_in_an_answer_costs_the_pictures(self):
        # The picture may show it after the last snapshot of the page.
        picture = {"attachments/1": PNG}
        self.leave("code", {"resources/a.json": json.dumps({"code": "7JR8-HYHZ"}), **picture})
        self.leave("own", {"resources/a.json": json.dumps({"rootToken": ROOT}), **picture})
        called = {"_apiRequestRef": "request-context@1", "request": {}, "response": {"content": {"_file": "resources/b.json"}}}
        self.leave("the test's own call", {"resources/b.json": json.dumps({"token": "mcpToken99"}), "0-trace.network": json.dumps({"snapshot": called}), **picture})
        self.assertEqual(self.clean(), ["code"])
        self.assertEqual(list(self.left("code")), ["resources/a.json"])
        for test in ("own", "the test's own call"):
            self.assertIn("attachments/1", self.left(test))

    def test_packed_content_is_left_out(self):
        self.leave("t", {"resources/export.gz": b"\x1f\x8b packed", "0-trace.trace": "{}"})
        self.clean()
        self.assertEqual(list(self.left("t")), ["0-trace.trace"])

    def test_only_failed_tests_are_copied(self):
        (self.results / "passed").mkdir(parents=True)
        (self.results / "passed" / "shot.png").write_bytes(PNG)
        self.clean()
        self.assertEqual([f.name for f in self.out.iterdir()], ["server.log"])

    def test_nothing_is_left_when_a_token_is(self):
        self.leave("t", {"resources/a.txt": f"?token={HOOK}"})
        with mock.patch.object(qa, "without", lambda data, secrets: data), self.assertRaises(SystemExit):
            self.clean()
        self.assertFalse(self.out.exists())


if __name__ == "__main__":
    unittest.main()
