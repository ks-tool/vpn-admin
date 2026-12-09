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

package models

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
)

// The fingerprint is the ssh-keygen -lf form of the key's wire form.
func TestHostKeyFingerprint(t *testing.T) {
	_, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	public, err := ssh.NewPublicKey(privateKey.Public())
	if err != nil {
		t.Fatal(err)
	}
	key := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(public)))

	if got, want := HostKeyFingerprint(key), ssh.FingerprintSHA256(public); got != want || !strings.HasPrefix(got, "SHA256:") {
		t.Fatalf("fingerprint = %q, want %q", got, want)
	}
	for _, invalid := range []string{"", "not a key"} {
		if got := HostKeyFingerprint(invalid); got != "" {
			t.Errorf("fingerprint of %q = %q, want none", invalid, got)
		}
	}
}

// JSON is where the view matters: the secrets must not be in it under any
// field name, while the flags and the fingerprint are.
func TestServerViewJSONCarriesNoSecrets(t *testing.T) {
	srv := Server{
		SSH: SSHConfig{Host: "192.0.2.1", User: "deploy", Key: "/keys/deploy", KeyData: "KEY BODY", Password: "PASSWORD", HostKey: "ssh-ed25519 AAAAKEY"},
		Agent: Agent{Address: "127.0.0.1:8080", Installed: true, TLS: &AgentTLS{
			CA:     CertKeyPair{Certificate: "CA CERT", PrivateKey: "CA KEY"},
			Server: CertKeyPair{Certificate: "SERVER CERT", PrivateKey: "SERVER KEY"},
			Client: CertKeyPair{Certificate: "CLIENT CERT", PrivateKey: "CLIENT KEY"},
		}, MonitoringDisabled: true},
		Unmanaged: true,
	}

	encoded, err := json.Marshal(srv.View())
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"KEY BODY", "PASSWORD", "CA KEY", "SERVER KEY", "CLIENT KEY", "keyData", "password", "\"pk\""} {
		if strings.Contains(string(encoded), secret) {
			t.Errorf("the view carries %q: %s", secret, encoded)
		}
	}
	for _, expected := range []string{"\"host\":\"192.0.2.1\"", "\"key\":\"/keys/deploy\"", "\"hasKeyData\":true", "\"hasPassword\":true", "\"hostKey\":\"ssh-ed25519 AAAAKEY\"", "\"tlsConfigured\":true", "\"installed\":true", "\"monitoringDisabled\":true", "\"unmanaged\":true"} {
		if !strings.Contains(string(encoded), expected) {
			t.Errorf("the view lacks %s: %s", expected, encoded)
		}
	}
}
