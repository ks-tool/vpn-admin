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
	"fmt"
	"uuid"

	"golang.org/x/crypto/ssh"
)

type Server struct {
	ID   uuid.UUID  `json:"id"`
	Name string     `json:"name"`
	Info ServerInfo `json:"info"`

	SSH   SSHConfig `json:"ssh"`
	Agent Agent     `json:"agent"`

	// Unmanaged marks inventory migrated from v1 until a v2 agent with the
	// required provider successfully adopts its resources.
	Unmanaged bool `json:"unmanaged,omitempty"`
}

type ServerInfo struct {
	Description string   `json:"description,omitempty"`
	Location    string   `json:"location,omitempty"`
	Tags        []string `json:"tags,omitempty"`
}

type SSHConfig struct {
	Host string `json:"host"`
	Port uint16 `json:"port,omitempty"`
	User string `json:"user,omitempty"`
	// Key is a path to the private key file on the machine running vpn-admin,
	// not the key body itself. Mutually exclusive with KeyData; KeyData takes
	// precedence when both are set (see internal/sshclient).
	Key string `json:"key,omitempty"`
	// KeyData holds an uploaded private key's raw PEM content, stored
	// directly in the database instead of referencing a path on disk.
	KeyData  string `json:"keyData,omitempty"`
	Password string `json:"password,omitempty"`
	// HostKey pins the server's public host key, in authorized_keys form, as
	// recorded on the first connection made to it (see sshclient.DialTrusted).
	// Every later connection has to present the same key.
	HostKey string `json:"hostKey,omitempty"`
}

// ServerView is a server as the service hands it out: everything a caller
// needs to show and edit one, without the secrets kept to reach it. The stored
// SSH credentials and the agent's TLS private keys are never part of a
// response — the view only says which of them are set, and an edit that sends
// none of them back keeps the stored ones (see service.UpdateServer).
type ServerView struct {
	ID   uuid.UUID  `json:"id"`
	Name string     `json:"name"`
	Info ServerInfo `json:"info"`

	SSH   SSHView   `json:"ssh"`
	Agent AgentView `json:"agent"`

	Unmanaged bool `json:"unmanaged,omitempty"`
}

// View is srv without its secrets (see ServerView).
func (srv Server) View() ServerView {
	return ServerView{
		ID:        srv.ID,
		Name:      srv.Name,
		Info:      srv.Info,
		SSH:       srv.SSH.View(),
		Agent:     srv.Agent.View(),
		Unmanaged: srv.Unmanaged,
	}
}

// SSHView is the SSH endpoint of a server and which credentials are stored
// for it, never the credentials themselves.
type SSHView struct {
	Host string `json:"host"`
	Port uint16 `json:"port,omitempty"`
	User string `json:"user,omitempty"`
	Key  string `json:"key,omitempty"`
	// HasKeyData and HasPassword report an uploaded key and a password in
	// storage; neither is returned (see SSHConfig).
	HasKeyData  bool `json:"hasKeyData,omitempty"`
	HasPassword bool `json:"hasPassword,omitempty"`
	// HostKey is the pinned public host key, empty until the first connection
	// recorded it.
	HostKey string `json:"hostKey,omitempty"`
	// HostKeyFingerprint is HostKey the way ssh-keygen -lf prints it.
	HostKeyFingerprint string `json:"hostKeyFingerprint,omitempty"`
}

// View is cfg without its secrets (see SSHView).
func (cfg SSHConfig) View() SSHView {
	return SSHView{
		Host:               cfg.Host,
		Port:               cfg.Port,
		User:               cfg.User,
		Key:                cfg.Key,
		HasKeyData:         len(cfg.KeyData) > 0,
		HasPassword:        len(cfg.Password) > 0,
		HostKey:            cfg.HostKey,
		HostKeyFingerprint: HostKeyFingerprint(cfg.HostKey),
	}
}

// HostKeyFingerprint returns key — a host key in authorized_keys form — as
// "SHA256:" followed by the base64 SHA-256 of its wire form, or "" when key
// is empty or not a public key.
func HostKeyFingerprint(key string) string {
	public, _, _, _, err := ssh.ParseAuthorizedKey([]byte(key))
	if err != nil {
		return ""
	}
	return ssh.FingerprintSHA256(public)
}

type Agent struct {
	Address   string    `json:"addr"`
	TLS       *AgentTLS `json:"tls,omitempty"`
	Installed bool      `json:"installed,omitempty"`

	// MonitoringDisabled, when true, turns off the agent's CPU/RAM/network/
	// peer metrics collection (see Service.SetServerMonitoring). Zero value
	// (false) keeps monitoring enabled, matching the agent's own default.
	MonitoringDisabled bool `json:"monitoringDisabled,omitempty"`
}

// AgentView is an agent's connection settings and flags, without the TLS
// material the connection is made with.
type AgentView struct {
	Address   string `json:"addr"`
	Installed bool   `json:"installed,omitempty"`
	// TLSConfigured reports that the agent is reached directly over mTLS, with
	// certificates the admin issued and keeps to itself.
	TLSConfigured      bool `json:"tlsConfigured,omitempty"`
	MonitoringDisabled bool `json:"monitoringDisabled,omitempty"`
}

// View is a without its secrets (see AgentView).
func (a Agent) View() AgentView {
	return AgentView{
		Address:            a.Address,
		Installed:          a.Installed,
		TLSConfigured:      !a.TLS.IsZero(),
		MonitoringDisabled: a.MonitoringDisabled,
	}
}

// AgentStatus is the health and migration state of a server's agent shown on
// the dashboard (see Service.ServerAgentStatus), color-coded on the frontend.
type AgentStatus string

const (
	// AgentStatusOK (green): the agent is reachable and answering — which for an
	// SSH-tunnelled server also means its tunnel is up.
	AgentStatusOK AgentStatus = "ok"
	// AgentStatusDown (red): the connection to the agent is down — the SSH
	// tunnel could not be brought up, or an mTLS agent (reached directly) is
	// unreachable.
	AgentStatusDown AgentStatus = "down"
	// AgentStatusDegraded (amber): the SSH tunnel is up but the agent behind it
	// isn't responding, or the state is otherwise indeterminate.
	AgentStatusDegraded AgentStatus = "degraded"
	// AgentStatusUnmanaged (amber): v1 inventory is waiting for a v2 agent with
	// the AWG provider to adopt it.
	AgentStatusUnmanaged AgentStatus = "unmanaged"
)

// AgentTLS holds the mTLS material for direct (non-tunnelled) communication
// with the agent on a public ("white") IP. CA is kept so vpn-admin can
// re-issue Server/Client certs later (e.g. on renewal) without invalidating
// the other side. Server is deployed to the agent; Client is used by
// vpn-admin itself when dialing the agent directly.
type AgentTLS struct {
	CA     CertKeyPair `json:"ca"`
	Server CertKeyPair `json:"server"`
	Client CertKeyPair `json:"client"`
}

type CertKeyPair struct {
	Certificate string `json:"cert"`
	PrivateKey  string `json:"pk"`
}

func (t *AgentTLS) IsZero() bool {
	return t == nil || len(t.CA.Certificate) == 0
}

func (cfg SSHConfig) IsZero() bool {
	return len(cfg.Host) == 0
}

func (cfg SSHConfig) Validate() error {
	if len(cfg.Host) == 0 {
		return fmt.Errorf("SSH host is required")
	}
	if len(cfg.User) == 0 {
		return fmt.Errorf("SSH user is required")
	}
	if len(cfg.Key) == 0 && len(cfg.KeyData) == 0 && len(cfg.Password) == 0 {
		return fmt.Errorf("SSH auth required: provide key or password")
	}
	return nil
}
