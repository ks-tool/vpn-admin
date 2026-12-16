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

package service

import (
	"crypto/rand"
	"encoding/base64"
	"testing"

	"golang.org/x/crypto/curve25519"
)

// testKey is a WireGuard key pair the way specs and secrets carry it: base64.
type testKey struct {
	private string
	public  string
}

// String is the private key, the way a secret carries it.
func (k testKey) String() string {
	return k.private
}

func newTestKey(t *testing.T) testKey {
	t.Helper()
	private := make([]byte, 32)
	if _, err := rand.Read(private); err != nil {
		t.Fatal(err)
	}
	return testKey{private: base64.StdEncoding.EncodeToString(private), public: testPublicKey(t, base64.StdEncoding.EncodeToString(private))}
}

// testPublicKey derives the public key of a private one, as a provider does
// when a secret is imported.
func testPublicKey(t *testing.T, private string) string {
	t.Helper()
	raw, err := base64.StdEncoding.DecodeString(private)
	if err != nil || len(raw) != 32 {
		t.Fatalf("invalid private key: %v", err)
	}
	public, err := curve25519.X25519(raw, curve25519.Basepoint)
	if err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(public)
}

func resourceTestKey(t *testing.T) testKey {
	return newTestKey(t)
}

func resourceTestPublicKey(key testKey) string {
	return key.public
}
