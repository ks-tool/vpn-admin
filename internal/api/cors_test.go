/*
  Copyright © 2026 Alexey Shulutkov <github@shulutkov.ru>

  Licensed under the Apache License, Version 2.0 (the "License");
  you may not use this file except in compliance with the License.
  You may obtain a copy of the License at

  	http://www.apache.org/licenses/LICENSE-2.0

  Unless required by applicable law or agreed to in writing, software
  distributed under the License is distributed on an "AS IS" BASIS,
  WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
  See the License for the specific language governing permissions and
  limitations under the License.
*/

package api

import (
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
)

// The session cookie is what makes a cross-origin request worth forging: only
// the origins on the list may send one, and nobody else learns that the API
// would answer them.
func TestCorsMiddlewareAllowsOnlyListedOrigins(t *testing.T) {
	calls := 0
	handler := CorsMiddleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls++
		w.WriteHeader(http.StatusTeapot)
	}), []string{"http://localhost:5173"})

	for _, test := range []struct {
		origin  string
		allowed bool
	}{
		{origin: "http://localhost:5173", allowed: true},
		{origin: "http://localhost:5174"},
		{origin: "https://localhost:5173"},
		{origin: "http://evil.example"},
		{origin: "null"},
	} {
		req := httptest.NewRequest(http.MethodGet, "/servers/", nil)
		req.Header.Set("Origin", test.origin)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)

		if w.Code != http.StatusTeapot {
			t.Errorf("%s: status = %d, want the handler's 418", test.origin, w.Code)
		}
		allowed := w.Header().Get("Access-Control-Allow-Origin")
		if test.allowed && (allowed != test.origin || w.Header().Get("Access-Control-Allow-Credentials") != "true" || w.Header().Get("Vary") != "Origin") {
			t.Errorf("%s: allowed origin = %q, headers %v", test.origin, allowed, w.Header())
		}
		if !test.allowed && (len(allowed) > 0 || len(w.Header().Get("Access-Control-Allow-Credentials")) > 0) {
			t.Errorf("%s: an origin that is not on the list was allowed: %v", test.origin, w.Header())
		}
	}

	// A request without an Origin is not cross-origin at all.
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/servers/", nil))
	if len(w.Header().Get("Access-Control-Allow-Origin")) > 0 || calls != 6 {
		t.Fatalf("same-origin request: headers %v, calls %d", w.Header(), calls)
	}
}

// Preflights are answered by the middleware itself, with the headers only for
// an allowed origin — the browser then refuses the request that would follow.
func TestCorsMiddlewareAnswersPreflights(t *testing.T) {
	calls := 0
	handler := CorsMiddleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls++
	}), []string{"http://localhost:5173"})

	for _, test := range []struct {
		origin  string
		allowed bool
	}{
		{origin: "http://localhost:5173", allowed: true},
		{origin: "http://evil.example"},
	} {
		req := httptest.NewRequest(http.MethodOptions, "/servers/", nil)
		req.Header.Set("Origin", test.origin)
		req.Header.Set("Access-Control-Request-Method", http.MethodPut)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)

		if w.Code != http.StatusNoContent {
			t.Errorf("%s: preflight status = %d, want 204", test.origin, w.Code)
		}
		if allowed := w.Header().Get("Access-Control-Allow-Origin"); allowed != map[bool]string{true: test.origin, false: ""}[test.allowed] {
			t.Errorf("%s: allowed origin = %q", test.origin, allowed)
		}
		if methods := w.Header().Get("Access-Control-Allow-Methods"); (len(methods) > 0) != test.allowed {
			t.Errorf("%s: allowed methods = %q", test.origin, methods)
		}
	}
	if calls != 0 {
		t.Fatalf("a preflight reached the handler %d time(s)", calls)
	}

	// A plain OPTIONS is a request of its own, not a preflight.
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodOptions, "/servers/", nil))
	if w.Code != http.StatusOK || calls != 1 {
		t.Fatalf("plain OPTIONS: status %d, calls %d", w.Code, calls)
	}
}

func TestParseCorsOrigins(t *testing.T) {
	raw := " http://localhost:5173/ ,https://admin.example , ,/relative,http:///no-host,ftp://files.example"
	origins := ParseCorsOrigins(raw)
	if !slices.Equal(origins, []string{"http://localhost:5173", "https://admin.example", "ftp://files.example"}) {
		t.Fatalf("origins = %q", origins)
	}
	if origins := ParseCorsOrigins(""); len(origins) != 0 {
		t.Fatalf("an empty setting allowed origins: %q", origins)
	}
	if origins := ParseCorsOrigins(" , ,"); len(origins) != 0 {
		t.Fatalf("blank entries allowed origins: %q", origins)
	}
}

// The session travels in a Secure cookie whenever it was issued over TLS.
func TestSessionCookieIsSecureOverTLS(t *testing.T) {
	cookie := sessionCookie(&http.Request{}, "token", 60)
	if cookie.Secure || !cookie.HttpOnly || cookie.SameSite != http.SameSiteLaxMode || cookie.Value != "token" || cookie.MaxAge != 60 {
		t.Fatalf("cookie over plain HTTP = %+v", cookie)
	}
	cookie = sessionCookie(&http.Request{TLS: &tls.ConnectionState{}}, "token", 60)
	if !cookie.Secure {
		t.Fatalf("cookie over TLS is not Secure: %+v", cookie)
	}
}
