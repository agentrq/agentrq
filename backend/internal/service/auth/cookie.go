// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package auth

import "net/http"

// maxSameNameCookies bounds how many cookies of one name are tried.
const maxSameNameCookies = 10

// OwnCookie picks which value to read of the cookies a request carries under
// one name, in its order: the first that check, this server's own, accepts.
// With none it is the first, for the caller to refuse as it would a lone one,
// and "" with no cookie.
//
// Every cookie is read through it: a server on a parent domain sets its
// cookies for every host below, so a browser sends both, the older first.
func OwnCookie[T any](values []string, check func(string) (T, error)) string {
	if len(values) == 0 {
		return ""
	}
	// A lone one is not checked here: the caller checks it anyway.
	if len(values) > 1 {
		for _, v := range values[:min(len(values), maxSameNameCookies)] {
			if _, err := check(v); err == nil {
				return v
			}
		}
	}
	return values[0]
}

// CookieValues are the values of r's cookies named name, for OwnCookie.
func CookieValues(r *http.Request, name string) []string {
	var values []string
	for _, c := range r.CookiesNamed(name) {
		values = append(values, c.Value)
	}
	return values
}
