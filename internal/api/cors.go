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
	"net/http"
	"net/url"
	"strings"

	"github.com/rs/zerolog/log"
)

// ParseCorsOrigins reads a comma-separated list of origins allowed to make
// requests with their cookies (VPN_ADMIN_CORS_ORIGINS), each as
// scheme://host[:port]. Entries that are not an origin are dropped with a
// warning; an empty list allows no origin (see CorsMiddleware).
func ParseCorsOrigins(raw string) []string {
	var origins []string
	for _, entry := range strings.Split(raw, ",") {
		origin := strings.TrimRight(strings.TrimSpace(entry), "/")
		parsed, err := url.Parse(origin)
		if err != nil || len(parsed.Scheme) == 0 || len(parsed.Host) == 0 || len(parsed.Path) > 0 {
			if len(origin) > 0 {
				log.Warn().Str("origin", origin).Msg("ignoring an origin that is not scheme://host[:port]")
			}
			continue
		}
		origins = append(origins, origin)
	}
	return origins
}

// CorsMiddleware lets the origins given — and no others — make requests with
// their cookies, so a page served from one of them may call the API as the
// logged-in user. The SPA and the API share an origin in a deployment and
// need none of this; the list is for a development server that serves the SPA
// from another one.
//
// Each request's Origin is checked against the list, never reflected: with
// credentials allowed, reflecting would let any site the operator visits act
// as them against the admin.
func CorsMiddleware(next http.Handler, origins []string) http.Handler {
	allowed := make(map[string]struct{}, len(origins))
	for _, origin := range origins {
		allowed[origin] = struct{}{}
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if _, ok := allowed[origin]; !ok {
			origin = ""
		}
		if len(origin) > 0 {
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Access-Control-Allow-Credentials", "true")
			w.Header().Set("Vary", "Origin")
		}
		// A preflight carries no credentials and says nothing about the
		// session, so it is answered here for every origin — without the
		// headers, a browser refuses the request that would follow.
		if r.Method == http.MethodOptions && r.Header.Get("Access-Control-Request-Method") != "" {
			if len(origin) > 0 {
				w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
				w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}
