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
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"testing"

	"github.com/ks-tool/vpn-admin/models"
	"uuid"

	"golang.org/x/crypto/ssh"
)

// TestUpdateServerSwitchesSSHAuthMethod locks the credential-merge rule in
// UpdateServer: the one credential the user actually entered decides the auth
// method and clears the others, while an edit that carries no credential
// preserves the stored ones. The bug this guards against: switching key→password
// left the old key set, and Dial prefers a key (sshclient.authMethod), so the
// tunnel kept failing with "attempted methods [publickey]".
func TestUpdateServerSwitchesSSHAuthMethod(t *testing.T) {
	base := func() models.SSHConfig {
		return models.SSHConfig{Host: "example.invalid", Port: 22, User: "deploy"}
	}

	t.Run("key to password clears the key", func(t *testing.T) {
		svc := newTestService(t)
		srv, err := svc.CreateServer(ServerInput{
			Name: "s", SSH: withKeyData(base(), "KEYBODY"),
		})
		if err != nil {
			t.Fatalf("CreateServer: %v", err)
		}

		updated, err := svc.UpdateServer(srv.ID.String(), ServerInput{
			Name: "s", SSH: withPassword(base(), "secret"),
		})
		if err != nil {
			t.Fatalf("UpdateServer: %v", err)
		}
		stored := storedServer(t, svc, srv.ID)
		if stored.SSH.KeyData != "" || stored.SSH.Key != "" {
			t.Errorf("key not cleared on switch to password: key=%q keyData=%q", stored.SSH.Key, stored.SSH.KeyData)
		}
		if stored.SSH.Password != "secret" {
			t.Errorf("password = %q, want %q", stored.SSH.Password, "secret")
		}
		if updated.SSH.HasKeyData || !updated.SSH.HasPassword {
			t.Errorf("response reports the wrong credentials: %+v", updated.SSH)
		}
	})

	t.Run("password to key clears the password", func(t *testing.T) {
		svc := newTestService(t)
		srv, err := svc.CreateServer(ServerInput{
			Name: "s", SSH: withPassword(base(), "secret"),
		})
		if err != nil {
			t.Fatalf("CreateServer: %v", err)
		}

		updated, err := svc.UpdateServer(srv.ID.String(), ServerInput{
			Name: "s", SSH: withKeyData(base(), "KEYBODY"),
		})
		if err != nil {
			t.Fatalf("UpdateServer: %v", err)
		}
		stored := storedServer(t, svc, srv.ID)
		if stored.SSH.Password != "" {
			t.Errorf("password not cleared on switch to key: %q", stored.SSH.Password)
		}
		if stored.SSH.KeyData != "KEYBODY" {
			t.Errorf("keyData = %q, want %q", stored.SSH.KeyData, "KEYBODY")
		}
		if !updated.SSH.HasKeyData || updated.SSH.HasPassword {
			t.Errorf("response reports the wrong credentials: %+v", updated.SSH)
		}
	})

	t.Run("unrelated edit preserves stored credentials", func(t *testing.T) {
		svc := newTestService(t)
		srv, err := svc.CreateServer(ServerInput{
			Name: "s", SSH: withPassword(base(), "secret"),
		})
		if err != nil {
			t.Fatalf("CreateServer: %v", err)
		}

		// The form never re-sends the password on an unrelated change (here a
		// port bump), so it arrives empty — must not wipe the stored one.
		noCreds := base()
		noCreds.Port = 2222
		updated, err := svc.UpdateServer(srv.ID.String(), ServerInput{Name: "s", SSH: noCreds})
		if err != nil {
			t.Fatalf("UpdateServer: %v", err)
		}
		if stored := storedServer(t, svc, srv.ID); stored.SSH.Password != "secret" {
			t.Errorf("password wiped by unrelated edit: %q", stored.SSH.Password)
		}
		if updated.SSH.Port != 2222 || !updated.SSH.HasPassword {
			t.Errorf("response = %+v, want port 2222 and the stored password reported", updated.SSH)
		}
	})
}

// storedServer is the server as storage holds it, secrets included.
func storedServer(t *testing.T, svc *Service, id uuid.UUID) models.Server {
	t.Helper()
	srv, err := svc.store.Servers().Get(id)
	if err != nil {
		t.Fatal(err)
	}
	return *srv
}

func TestUpdateServerCredentialsResetPassphraseWithoutFailingSave(t *testing.T) {
	base := func() models.SSHConfig {
		return models.SSHConfig{Host: "example.invalid", Port: 22, User: "deploy"}
	}
	newKey := encryptedServiceTestKey(t, "new-passphrase")
	for _, test := range []struct {
		name   string
		ssh    models.SSHConfig
		direct bool
	}{
		{name: "keyData", ssh: withKeyData(base(), string(newKey))},
		{name: "key path", ssh: models.SSHConfig{Host: "example.invalid", Port: 22, User: "deploy", Key: "/new/key"}, direct: true},
		{name: "password", ssh: withPassword(base(), "new-password"), direct: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			svc := newTestService(t)
			srv, err := svc.CreateServer(ServerInput{Name: "s", SSH: withKeyData(base(), "OLDKEY")})
			if err != nil {
				t.Fatal(err)
			}
			svc.tunnels.SetPassphrase(srv.ID, "old-passphrase", true)
			agent := models.Agent{}
			if test.direct {
				agent.TLS = &models.AgentTLS{CA: models.CertKeyPair{Certificate: "direct-connection"}}
			}
			updated, err := svc.UpdateServer(srv.ID.String(), ServerInput{Name: "s", SSH: test.ssh, Agent: agent})
			if err != nil {
				t.Fatalf("saved credential update returned an error: %v", err)
			}
			if got := svc.tunnels.PassphraseFor(srv.ID); len(got) != 0 {
				t.Fatalf("stale passphrase survived credential update: %q", got)
			}
			stored, err := svc.store.Servers().Get(srv.ID)
			if err != nil {
				t.Fatal(err)
			}
			if stored.SSH != test.ssh {
				t.Fatalf("credentials were not saved: stored=%+v want=%+v", stored.SSH, test.ssh)
			}
			if updated.SSH.HasKeyData != (len(test.ssh.KeyData) > 0) || updated.SSH.HasPassword != (len(test.ssh.Password) > 0) {
				t.Fatalf("response reports other credentials than were saved: %+v want=%+v", updated.SSH, test.ssh)
			}
		})
	}
}

func encryptedServiceTestKey(t *testing.T, passphrase string) []byte {
	t.Helper()
	_, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	block, err := ssh.MarshalPrivateKeyWithPassphrase(privateKey, "test", []byte(passphrase))
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(block)
}

func withKeyData(c models.SSHConfig, data string) models.SSHConfig {
	c.KeyData = data
	return c
}

func withPassword(c models.SSHConfig, pw string) models.SSHConfig {
	c.Password = pw
	return c
}
