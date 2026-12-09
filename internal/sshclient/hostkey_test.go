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

package sshclient

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"errors"
	"net"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/ks-tool/vpn-admin/models"

	"golang.org/x/crypto/ssh"
)

// hostKeySigner is a fresh host key of the given kind: "ed25519" or "ecdsa".
func hostKeySigner(t *testing.T, kind string) ssh.Signer {
	t.Helper()
	if kind == "ecdsa" {
		key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		signer, err := ssh.NewSignerFromSigner(key)
		if err != nil {
			t.Fatal(err)
		}
		return signer
	}
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return signer
}

// serveHostKey is an in-process sshd presenting signers as its host keys. It
// accepts any password and answers nothing beyond the handshake.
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

// hostKeyConfig reaches addr by password.
func hostKeyConfig(t *testing.T, addr string) models.SSHConfig {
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

func TestDialTrustedRecordsTheHostKeyOnFirstUseAndRefusesAChangedOne(t *testing.T) {
	signer := hostKeySigner(t, "ed25519")
	cfg := hostKeyConfig(t, serveHostKey(t, signer))

	var recorded string
	client, err := DialTrusted(cfg, "", func(key string) { recorded = key })
	if err != nil {
		t.Fatalf("first connection: %v", err)
	}
	_ = client.Close()
	if recorded != authorizedHostKey(signer) {
		t.Fatalf("recorded host key = %q, want %q", recorded, authorizedHostKey(signer))
	}

	// The recorded key is the pin the next connection is checked against.
	cfg.HostKey = recorded
	var trusted int
	if client, err = DialTrusted(cfg, "", func(string) { trusted++ }); err != nil {
		t.Fatalf("connection with the pinned key: %v", err)
	}
	_ = client.Close()
	if trusted != 0 {
		t.Fatalf("a pinned server was trusted %d more time(s)", trusted)
	}

	// Another server answering under the same address is not connected to.
	replacement := hostKeySigner(t, "ed25519")
	moved := hostKeyConfig(t, serveHostKey(t, replacement))
	moved.HostKey = recorded
	client, err = Dial(moved, "")
	if err == nil {
		_ = client.Close()
		t.Fatal("a server presenting another host key than the pinned one was connected to")
	}
	var mismatch *HostKeyMismatchError
	if !errors.As(err, &mismatch) {
		t.Fatalf("error = %T %v, want *HostKeyMismatchError", err, err)
	}
	if mismatch.Addr != moved.Host+":"+strconv.FormatUint(uint64(moved.Port), 10) {
		t.Errorf("address = %q", mismatch.Addr)
	}
	if mismatch.Expected != ssh.FingerprintSHA256(signer.PublicKey()) || mismatch.Presented != ssh.FingerprintSHA256(replacement.PublicKey()) {
		t.Errorf("fingerprints = %q and %q", mismatch.Expected, mismatch.Presented)
	}
	if mismatch.PresentedKey != authorizedHostKey(replacement) {
		t.Errorf("presented key = %q", mismatch.PresentedKey)
	}
	if !strings.Contains(err.Error(), sshHostKeyMarker) {
		t.Errorf("error carries no marker for the frontend: %q", err.Error())
	}

	// A malformed pin is an error, not an open connection.
	cfg.HostKey = "not a key"
	if _, err = Dial(cfg, ""); err == nil || !strings.Contains(err.Error(), "pinned host key") {
		t.Fatalf("malformed pin: %v", err)
	}
}

// A server usually holds one host key per algorithm and answers with the
// client's favourite among them. Once a key of a less preferred algorithm is
// the pin, that algorithm is offered first — the server keeps answering with
// the pinned key after an admin adds, say, an ed25519 key next to the pinned
// ecdsa one.
func TestPinnedHostKeyAlgorithmIsOfferedFirst(t *testing.T) {
	pinned := hostKeySigner(t, "ecdsa")
	cfg := hostKeyConfig(t, serveHostKey(t, hostKeySigner(t, "ed25519"), pinned))
	cfg.HostKey = authorizedHostKey(pinned)

	client, err := Dial(cfg, "")
	if err != nil {
		t.Fatalf("a server that still holds the pinned key was refused: %v", err)
	}
	_ = client.Close()
}

func TestHostKeyAlgorithmsLeadWithThePinnedKeysOwn(t *testing.T) {
	for _, test := range []struct {
		key  ssh.PublicKey
		want []string
	}{
		{key: hostKeySigner(t, "ecdsa").PublicKey(), want: []string{ssh.KeyAlgoECDSA256, ssh.KeyAlgoED25519, ssh.KeyAlgoRSASHA512, ssh.KeyAlgoRSASHA256, ssh.KeyAlgoECDSA384, ssh.KeyAlgoECDSA521}},
		{key: hostKeySigner(t, "ed25519").PublicKey(), want: []string{ssh.KeyAlgoED25519, ssh.KeyAlgoRSASHA512, ssh.KeyAlgoRSASHA256, ssh.KeyAlgoECDSA256, ssh.KeyAlgoECDSA384, ssh.KeyAlgoECDSA521}},
		{key: &fakePublicKey{typ: ssh.KeyAlgoRSA}, want: []string{ssh.KeyAlgoRSASHA512, ssh.KeyAlgoRSASHA256, ssh.KeyAlgoRSA, ssh.KeyAlgoED25519, ssh.KeyAlgoECDSA256, ssh.KeyAlgoECDSA384, ssh.KeyAlgoECDSA521}},
	} {
		if got := hostKeyAlgorithms(test.key); !slices.Equal(got, test.want) {
			t.Errorf("%s: algorithms = %v, want %v", test.key.Type(), got, test.want)
		}
	}
	if got := hostKeyAlgorithms(&fakePublicKey{typ: "unknown"}); got != nil {
		t.Errorf("an unknown key type got algorithms %v", got)
	}
}

// fakePublicKey is a public key of a given algorithm with no key material,
// enough for hostKeyAlgorithms, which only looks at the type.
type fakePublicKey struct{ typ string }

func (k *fakePublicKey) Type() string                        { return k.typ }
func (k *fakePublicKey) Marshal() []byte                     { return nil }
func (k *fakePublicKey) Verify([]byte, *ssh.Signature) error { return errors.New("not a key") }
