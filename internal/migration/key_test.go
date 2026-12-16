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

package migration

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"testing"
)

// rfc7748 encodes the key pair of RFC 7748 section 6.1 as hex.
type rfc7748 struct{ private, public string }

var alice = rfc7748{
	private: "77076d0a7318a57d3c16c17251b26645df4c2f87ebc0992ab177fba51db92c2a",
	public:  "8520f0098930a754748b7ddcb43ef75a0dbf3a0d26381af4eba4a98eaa9b4e6a",
}

func base64OfHex(t *testing.T, value string) string {
	t.Helper()
	raw, err := hex.DecodeString(value)
	if err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(raw)
}

// The public key a migrated peer is named by is plain X25519.
func TestV1KeyDerivesPublicKey(t *testing.T) {
	private, err := parseV1Key(base64OfHex(t, alice.private))
	if err != nil {
		t.Fatal(err)
	}
	if public := private.PublicKey().String(); public != base64OfHex(t, alice.public) {
		t.Fatalf("public key = %s", public)
	}
}

// awg-admin v1 stored a key as JSON bytes; in the database dump that is a
// base64 string of the 32 raw bytes.
func TestV1KeyReadsItsStoredForm(t *testing.T) {
	stored := base64OfHex(t, alice.private)
	var record struct {
		PrivateKey v1Key `json:"pk"`
	}
	if err := json.Unmarshal([]byte(`{"pk":"`+stored+`"}`), &record); err != nil {
		t.Fatal(err)
	}
	if record.PrivateKey.String() != stored {
		t.Fatalf("key = %s", record.PrivateKey.String())
	}
	var empty struct {
		PrivateKey v1Key `json:"pk"`
	}
	if err := json.Unmarshal([]byte(`{"pk":""}`), &empty); err != nil || empty.PrivateKey != (v1Key{}) {
		t.Fatalf("empty key = %v, %v", empty.PrivateKey, err)
	}
	short := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{1}, 31))
	if err := json.Unmarshal([]byte(`{"pk":"`+short+`"}`), &record); err == nil {
		t.Fatal("a key of another length was accepted")
	}
	if _, err := parseV1Key("not base64"); err == nil {
		t.Fatal("invalid base64 was accepted")
	}
	generated, err := generateV1Key()
	if err != nil || generated == (v1Key{}) || generated.PublicKey() == (v1Key{}) {
		t.Fatalf("generated key = %v, %v", generated, err)
	}
}
