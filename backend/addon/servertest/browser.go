// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package servertest

import (
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
)

// Origin is the web app's address on the server, unless Options.Config gives
// it another.
const Origin = "http://localhost:3000"

// Browser is a new person's browser: it keeps cookies and follows redirects,
// between the pretend hosts and the server, which answers at every other. A
// sign-in through an add-on's provider is one Get, when the provider, one of
// Options.Hosts, sends the person straight back:
//
//	b := s.Browser()
//	b.Get(servertest.Origin + "/api/v1/auth/google/login")
//	res, _ := b.Get(servertest.Origin + "/api/v1/auth/user") // signed in
func (s *Server) Browser() *http.Client {
	jar, _ := cookiejar.New(nil) // never fails
	return &http.Client{Jar: jar, Transport: page{s}}
}

// page sends what a browser asks for.
type page struct{ s *Server }

func (p page) RoundTrip(r *http.Request) (*http.Response, error) {
	h, ok := p.s.outside[r.URL.Host]
	if !ok {
		h = p.s
	}
	body := io.Reader(http.NoBody)
	if r.Body != nil {
		body = r.Body
		defer r.Body.Close()
	}
	in := httptest.NewRequestWithContext(r.Context(), r.Method, r.URL.String(), body)
	in.Header = r.Header.Clone()
	w := httptest.NewRecorder()
	h.ServeHTTP(w, in)
	res := w.Result()
	res.Request = r
	return res, nil
}
