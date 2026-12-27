// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"bufio"
	"bytes"
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/http2"
	"golang.org/x/net/http2/hpack"
)

func TestMayBePublic(t *testing.T) {
	for p, want := range map[string]bool{
		"/api/v1/public":                    true,
		"/API/v1/Public/addons/x":           true,
		"//api/v1//public/addons/x":         true,
		"/x/../api/v1/public/addons/x":      true,
		"/api/v1/x/y/../public/addons/x":    true,
		"/x/./y":                            true,
		"/api/v1/publicity":                 false,
		"/api/v1/workspaces":                false,
		"/api/v1/workspaces/public/uploads": false,
	} {
		if got := mayBePublic(p); got != want {
			t.Errorf("mayBePublic(%q) = %v, want %v", p, got, want)
		}
	}
}

// bounded answers with the body it was handed, behind the two that bound a
// public route's.
func bounded(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(PublicDeadline(PublicBody(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		// Past the body's deadline, the connection is still the sender's.
		if r.Header.Get("X-Slow") != "" {
			time.Sleep(2 * _publicBodyWait)
			if r.Context().Err() != nil {
				t.Error("the request was given up after its body was read")
			}
		}
		w.Header().Set("X-Length", strconv.FormatInt(r.ContentLength, 10))
		_, _ = w.Write(body)
	}), nil), nil))
	t.Cleanup(srv.Close)
	return srv
}

// ask sends raw bytes, then half closes when half says so, and answers the
// status and the body.
func ask(t *testing.T, srv *httptest.Server, request string, half bool) (int, string) {
	t.Helper()
	conn, err := net.Dial("tcp", srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	if _, err := io.WriteString(conn, request); err != nil {
		t.Fatal(err)
	}
	if half {
		_ = conn.(*net.TCPConn).CloseWrite()
	}
	res, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(body)
}

func TestAPublicRequestsBodyIsBounded(t *testing.T) {
	old := _publicBodyWait
	_publicBodyWait = 300 * time.Millisecond
	t.Cleanup(func() { _publicBodyWait = old })
	srv := bounded(t)
	const head = "POST /api/v1/public/addons/x HTTP/1.1\r\nHost: h\r\n"

	for name, c := range map[string]struct {
		request string
		half    bool
		status  int
		body    string
	}{
		"whole":               {head + "Content-Length: 5\r\n\r\nhello", false, 200, "hello"},
		"chunked":             {head + "Transfer-Encoding: chunked\r\n\r\n5\r\nhello\r\n0\r\n\r\n", false, 200, "hello"},
		"slow after its body": {head + "X-Slow: 1\r\nContent-Length: 5\r\n\r\nhello", false, 200, "hello"},
		"too large":           {head + "Content-Length: 1048577\r\n\r\n", false, 413, `{"error":{"message":"request body too large","code":413}}`},
		"too large, chunked":  {head + "Transfer-Encoding: chunked\r\n\r\n100001\r\n" + strings.Repeat("a", 1<<20+1), false, 413, `{"error":{"message":"request body too large","code":413}}`},
		"never sent":          {head + "Content-Length: 5\r\n\r\nhe", false, 408, `{"error":{"message":"the request body took too long","code":408}}`},
		"never ended":         {head + "Transfer-Encoding: chunked\r\n\r\n5\r\nhello\r\n", false, 408, `{"error":{"message":"the request body took too long","code":408}}`},
		"cut short":           {head + "Content-Length: 5\r\n\r\nhe", true, 400, `{"error":{"message":"the request body was cut short","code":400}}`},
	} {
		if status, body := ask(t, srv, c.request, c.half); status != c.status || body != c.body {
			t.Errorf("%s: %d %.80s", name, status, body)
		}
	}

	// Any other route's body is left as it comes, however large and slow.
	if status, body := ask(t, srv, "POST /api/v1/tasks HTTP/1.1\r\nHost: h\r\nContent-Length: 1048577\r\n\r\n"+strings.Repeat("a", 1048577), false); status != 200 || len(body) != 1048577 {
		t.Errorf("another route: %d, %d bytes", status, len(body))
	}
}

// Over HTTP/2 a request may say it has no body and keep its stream open.
func TestAPublicRequestOfNoLengthIsBoundedToo(t *testing.T) {
	old := _publicBodyWait
	_publicBodyWait = 300 * time.Millisecond
	t.Cleanup(func() { _publicBodyWait = old })
	srv := httptest.NewUnstartedServer(PublicDeadline(PublicBody(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
	}), nil), nil))
	srv.EnableHTTP2 = true
	srv.StartTLS()
	t.Cleanup(srv.Close)

	config := srv.Client().Transport.(*http.Transport).TLSClientConfig.Clone()
	config.NextProtos = []string{"h2"}
	conn, err := tls.Dial("tcp", srv.Listener.Addr().String(), config)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	var headers bytes.Buffer
	enc := hpack.NewEncoder(&headers)
	for _, f := range [][2]string{{":method", "POST"}, {":scheme", "https"}, {":authority", "example.com"}, {":path", "/api/v1/public/addons/x"}, {"content-length", "0"}} {
		_ = enc.WriteField(hpack.HeaderField{Name: f[0], Value: f[1]})
	}
	if _, err := io.WriteString(conn, http2.ClientPreface); err != nil {
		t.Fatal(err)
	}
	framer := http2.NewFramer(conn, conn)
	framer.ReadMetaHeaders = hpack.NewDecoder(4096, nil)
	if err := framer.WriteSettings(); err != nil {
		t.Fatal(err)
	}
	// The stream is not ended.
	if err := framer.WriteHeaders(http2.HeadersFrameParam{StreamID: 1, BlockFragment: headers.Bytes(), EndHeaders: true}); err != nil {
		t.Fatal(err)
	}
	for {
		frame, err := framer.ReadFrame()
		if err != nil {
			t.Fatalf("no answer: %v", err)
		}
		if answer, ok := frame.(*http2.MetaHeadersFrame); ok {
			if status := answer.PseudoValue("status"); status != "408" {
				t.Errorf("status = %s, want 408", status)
			}
			return
		}
	}
}
