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
	"encoding/json"
	"encoding/pem"
	"errors"
	"net"
	"strconv"
	"strings"
	"testing"

	"github.com/ks-tool/vpn-admin/internal/sshclient"
	"github.com/ks-tool/vpn-admin/models"

	"golang.org/x/crypto/ssh"
)

// serveHostKey is an in-process sshd presenting signers as its host keys: it
// takes any password and answers nothing beyond the handshake.
func serveHostKey(t *testing.T, signers ...ssh.Signer) string {
	t.Helper()
	config := &ssh.ServerConfig{
		PasswordCallback: func(conn ssh.ConnMetadata, password []byte) (*ssh.Permissions, error) {
			return nil, nil
		},
	}
	for _, signer := range signers {
		config.AddHostKey(signer)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				_, channels, requests, err := ssh.NewServerConn(conn, config)
				if err != nil {
					return
				}
				go ssh.DiscardRequests(requests)
				go func() {
					for channel := range channels {
						_ = channel.Reject(ssh.UnknownChannelType, "not supported")
					}
				}()
			}()
		}
	}()
	return listener.Addr().String()
}

func serviceHostKeySigner(t *testing.T) ssh.Signer {
	t.Helper()
	_, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(privateKey)
	if err != nil {
		t.Fatal(err)
	}
	return signer
}

// sshConfigFor reaches addr by password.
func sshConfigFor(t *testing.T, addr string) models.SSHConfig {
	t.Helper()
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatal(err)
	}
	number, err := strconv.ParseUint(port, 10, 16)
	if err != nil {
		t.Fatal(err)
	}
	return models.SSHConfig{Host: host, Port: uint16(number), User: "root", Password: "x"}
}

func authorizedHostKey(signer ssh.Signer) string {
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(signer.PublicKey())))
}

// A server is handed out without the secrets kept to reach it: the stored SSH
// credentials and the agent's TLS private keys stay in storage, and the
// response only reports that they exist.
func TestServerResponsesCarryNoSecrets(t *testing.T) {
	svc := newTestService(t)
	block, err := ssh.MarshalPrivateKey(ed25519.PrivateKey(mustGenerateKey(t)), "test")
	if err != nil {
		t.Fatal(err)
	}
	uploadedKey := string(pem.EncodeToMemory(block))
	password := "secret-password"

	created, err := svc.CreateServer(ServerInput{
		Name:  "s",
		SSH:   models.SSHConfig{Host: "example.invalid", User: "deploy", KeyData: uploadedKey, Password: password},
		Agent: models.Agent{Address: "127.0.0.1:8080"},
	})
	if err != nil {
		t.Fatal(err)
	}
	withTLS, err := svc.GenerateAgentTLS(created.ID.String())
	if err != nil {
		t.Fatal(err)
	}
	// What the edit form sends: no credential, no TLS material.
	updated, err := svc.UpdateServer(created.ID.String(), ServerInput{
		Name:  "s",
		SSH:   models.SSHConfig{Host: "example.invalid", User: "deploy"},
		Agent: models.Agent{Address: "127.0.0.1:8080"},
	})
	if err != nil {
		t.Fatal(err)
	}
	fetched, err := svc.GetServer(created.ID.String())
	if err != nil {
		t.Fatal(err)
	}
	listed, err := svc.ListServers()
	if err != nil || len(listed) != 1 {
		t.Fatalf("ListServers = %v, %v", listed, err)
	}

	for name, view := range map[string]*models.ServerView{
		"CreateServer":     created,
		"GenerateAgentTLS": withTLS,
		"UpdateServer":     updated,
		"GetServer":        fetched,
		"ListServers":      &listed[0],
	} {
		encoded, err := json.Marshal(view)
		if err != nil {
			t.Fatal(err)
		}
		for _, secret := range []string{uploadedKey, password, "PRIVATE KEY"} {
			if strings.Contains(string(encoded), secret) {
				t.Errorf("%s returned a secret: %s", name, encoded)
				break
			}
		}
		if !view.SSH.HasKeyData || !view.SSH.HasPassword {
			t.Errorf("%s does not report the stored credentials: %+v", name, view.SSH)
		}
		// CreateServer ran before any certificate was issued.
		if view.Agent.TLSConfigured != (name != "CreateServer") {
			t.Errorf("%s reports TLSConfigured = %v, want %v: %+v", name, view.Agent.TLSConfigured, name != "CreateServer", view.Agent)
		}
	}
	if stored := storedServer(t, svc, created.ID); stored.SSH.KeyData != uploadedKey || stored.SSH.Password != password || stored.Agent.TLS.IsZero() {
		t.Fatalf("the secrets were not kept in storage: %+v", stored.SSH)
	}
}

// The edit form never sees the agent's TLS material, so an edit that sends
// none must keep it; dropping it is an explicit decision in the input.
func TestUpdateServerKeepsTheAgentTLSUntilDropped(t *testing.T) {
	svc := newTestService(t)
	created, err := svc.CreateServer(ServerInput{Name: "s", SSH: models.SSHConfig{Host: "example.invalid", User: "deploy", Password: "x"}, Agent: models.Agent{Address: "127.0.0.1:8080"}})
	if err != nil {
		t.Fatal(err)
	}
	issued, err := svc.GenerateAgentTLS(created.ID.String())
	if err != nil {
		t.Fatal(err)
	}
	if !issued.Agent.TLSConfigured {
		t.Fatalf("GenerateAgentTLS does not report the configuration: %+v", issued.Agent)
	}
	current := storedServer(t, svc, created.ID)
	if err := svc.markAgentInstalled(&current); err != nil {
		t.Fatal(err)
	}

	edit := ServerInput{Name: "renamed", SSH: models.SSHConfig{Host: "example.invalid", User: "deploy"}, Agent: models.Agent{Address: "127.0.0.1:8080"}}
	kept, err := svc.UpdateServer(created.ID.String(), edit)
	if err != nil {
		t.Fatal(err)
	}
	if kept.Name != "renamed" || !kept.Agent.TLSConfigured || !kept.Agent.Installed {
		t.Fatalf("an unrelated edit lost what only the deploys and the TLS issue set: %+v", kept)
	}

	keep := true
	edit.AgentTLS = &keep
	edit.Agent.TLS = &models.AgentTLS{CA: models.CertKeyPair{Certificate: "replacement", PrivateKey: "replacement-key"}}
	replaced, err := svc.UpdateServer(created.ID.String(), edit)
	if err != nil {
		t.Fatal(err)
	}
	if stored := storedServer(t, svc, created.ID); !replaced.Agent.TLSConfigured || stored.Agent.TLS.CA.Certificate != "replacement" {
		t.Fatalf("material the input brings was not stored: %+v", stored.Agent.TLS)
	}

	edit.Agent.TLS = nil
	drop := false
	edit.AgentTLS = &drop
	dropped, err := svc.UpdateServer(created.ID.String(), edit)
	if err != nil {
		t.Fatal(err)
	}
	if dropped.Agent.TLSConfigured || !storedServer(t, svc, created.ID).Agent.TLS.IsZero() {
		t.Fatalf("the TLS material was not dropped: %+v", dropped.Agent)
	}
}

// The pinned host key belongs to the SSH endpoint: pointing a server at
// another host or port starts over, the key is recorded on the first
// connection to it.
func TestChangingTheSSHHostDropsThePinnedHostKey(t *testing.T) {
	// Loopback addresses with nothing listening: a connection attempt is
	// refused at once instead of timing out.
	svc := newTestService(t)
	pin := authorizedHostKey(serviceHostKeySigner(t))
	created, err := svc.CreateServer(ServerInput{Name: "s", SSH: models.SSHConfig{Host: "127.0.0.1", Port: 22, User: "root", Password: "x", HostKey: pin}})
	if err != nil {
		t.Fatal(err)
	}
	if created.SSH.HostKey != pin || created.SSH.HostKeyFingerprint != models.HostKeyFingerprint(pin) {
		t.Fatalf("the pin is not reported: %+v", created.SSH)
	}

	for _, test := range []struct {
		name string
		ssh  models.SSHConfig
		kept bool
	}{
		{name: "another user", ssh: models.SSHConfig{Host: "127.0.0.1", Port: 22, User: "admin", Password: "x"}, kept: true},
		{name: "another host", ssh: models.SSHConfig{Host: "127.0.0.2", Port: 22, User: "root", Password: "x"}},
		{name: "another port", ssh: models.SSHConfig{Host: "127.0.0.1", Port: 2222, User: "root", Password: "x"}},
	} {
		updated, err := svc.UpdateServer(created.ID.String(), ServerInput{Name: "s", SSH: test.ssh})
		if err != nil {
			t.Fatalf("%s: %v", test.name, err)
		}
		want := ""
		if test.kept {
			want = pin
		}
		if updated.SSH.HostKey != want || storedServer(t, svc, created.ID).SSH.HostKey != want {
			t.Errorf("%s: pinned host key = %q, want %q", test.name, updated.SSH.HostKey, want)
		}
	}
}

// The first connection to a server records its host key. A server that later
// presents another key is refused, and stays refused until the new key is
// trusted explicitly — which pins it.
func TestServerHostKeyIsPinnedOnFirstUseAndBlocksAChangedOne(t *testing.T) {
	signer := serviceHostKeySigner(t)
	svc := newTestService(t)
	created, err := svc.CreateServer(ServerInput{Name: "s", SSH: sshConfigFor(t, serveHostKey(t, signer))})
	if err != nil {
		t.Fatal(err)
	}

	srv := storedServer(t, svc, created.ID)
	if errs := svc.tunnels.OpenAll([]models.Server{srv}); errs[srv.ID] != nil {
		t.Fatalf("first connection: %v", errs[srv.ID])
	}
	pinned, err := svc.GetServer(created.ID.String())
	if err != nil {
		t.Fatal(err)
	}
	if pinned.SSH.HostKey != authorizedHostKey(signer) || pinned.SSH.HostKeyFingerprint != ssh.FingerprintSHA256(signer.PublicKey()) {
		t.Fatalf("the host key presented on the first connection was not pinned: %+v", pinned.SSH)
	}

	// The same address, another server answering: a reinstall, or someone in
	// between. The pin stays what it was and the connection stays closed.
	replacement := serviceHostKeySigner(t)
	srv = storedServer(t, svc, created.ID)
	srv.SSH = sshConfigFor(t, serveHostKey(t, replacement))
	srv.SSH.HostKey = pinned.SSH.HostKey
	if err := svc.store.Servers().Set(&srv); err != nil {
		t.Fatal(err)
	}
	err = svc.ensureTunnel(&srv)
	var mismatch *sshclient.HostKeyMismatchError
	if !errors.As(err, &mismatch) {
		t.Fatalf("a server presenting another host key was connected to: %v", err)
	}
	if mismatch.Expected != pinned.SSH.HostKeyFingerprint || mismatch.Presented != ssh.FingerprintSHA256(replacement.PublicKey()) {
		t.Fatalf("fingerprints = %q and %q", mismatch.Expected, mismatch.Presented)
	}

	// Trusting the key the server presents now is the way past it.
	trusted, err := svc.TrustServerHostKey(created.ID.String())
	if err != nil {
		t.Fatal(err)
	}
	if trusted.SSH.HostKey != authorizedHostKey(replacement) || trusted.SSH.HostKeyFingerprint != mismatch.Presented {
		t.Fatalf("the presented key was not pinned: %+v", trusted.SSH)
	}
	srv = storedServer(t, svc, created.ID)
	if err := svc.ensureTunnel(&srv); err != nil {
		t.Fatalf("the server is still refused after its key was trusted: %v", err)
	}
}

func mustGenerateKey(t *testing.T) ed25519.PrivateKey {
	t.Helper()
	_, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return privateKey
}
