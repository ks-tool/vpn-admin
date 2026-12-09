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
	"encoding/json"
	"fmt"
	"strings"

	"github.com/ks-tool/vpn-admin/models"
	"github.com/ks-tool/vpn-admin/storage"
)

type migratedPeerIdentity struct {
	interfaceRef string
	publicKey    string
	userRef      string
}

func (s *Service) repairMigratedTunnelPeers(serverID string) error {
	local, err := s.localProviderResources(serverID)
	if err != nil {
		return err
	}
	duplicates := make([]models.Resource, 0)
	providers := make(map[string]struct{})
	for _, item := range local {
		if item.Kind == "Peer" && strings.HasPrefix(item.Name, "Imported peer-") {
			duplicates = append(duplicates, item)
			providers[providerFromAPIVersion(item.APIVersion)] = struct{}{}
		}
	}
	if len(duplicates) == 0 {
		return nil
	}
	remote := make(map[string][]models.Resource)
	for provider := range providers {
		items, err := s.remoteProviderResources(serverID, provider)
		if err != nil {
			return err
		}
		remote[provider] = items
	}
	for _, duplicate := range duplicates {
		provider := providerFromAPIVersion(duplicate.APIVersion)
		identity, ok := decodeMigratedPeerIdentity(duplicate)
		if !ok || len(identity.userRef) > 0 {
			continue
		}
		canonical, ok := findRemoteTunnelPeer(remote[provider], identity)
		if !ok {
			continue
		}
		secret, err := s.store.Secrets().Get(duplicate.ID)
		if err != nil && !storage.IsNotFound(err) {
			return err
		}
		hasSecret := err == nil
		// Both resources name one live peer. Removing the duplicate takes that
		// peer off the interface, so it goes first: the canonical peer's secret
		// import right after reconciles the peer back on, with its key.
		if err := s.DeleteProviderResource(serverID, provider, duplicate.Kind, duplicate.Name); err != nil {
			return fmt.Errorf("remove duplicate peer %q: %w", duplicate.Name, err)
		}
		if hasSecret {
			moved := *secret
			moved.ResourceID = canonical.ID
			moved.ServerID = serverID
			if err := s.store.Secrets().Set(&moved); err != nil {
				return err
			}
		}
		if err := s.saveProviderResource(serverID, canonical); err != nil {
			return err
		}
		if hasSecret {
			definition, err := s.GetProviderSchema(serverID, provider)
			if err != nil {
				return err
			}
			if err := s.pushProviderResourceSecret(serverID, definition, canonical); err != nil {
				return err
			}
		}
	}
	return nil
}

func decodeMigratedPeerIdentity(item models.Resource) (migratedPeerIdentity, bool) {
	var spec struct {
		InterfaceRef string `json:"interfaceRef"`
		PublicKey    string `json:"publicKey"`
		UserRef      string `json:"userRef"`
	}
	if err := json.Unmarshal(item.Spec, &spec); err != nil || len(spec.InterfaceRef) == 0 || len(spec.PublicKey) == 0 {
		return migratedPeerIdentity{}, false
	}
	return migratedPeerIdentity{interfaceRef: spec.InterfaceRef, publicKey: spec.PublicKey, userRef: spec.UserRef}, true
}

func findRemoteTunnelPeer(resources []models.Resource, identity migratedPeerIdentity) (models.Resource, bool) {
	for _, item := range resources {
		if item.Kind != "Peer" || !strings.HasPrefix(item.Name, "tunnel-") {
			continue
		}
		candidate, ok := decodeMigratedPeerIdentity(item)
		if ok && candidate.interfaceRef == identity.interfaceRef && candidate.publicKey == identity.publicKey {
			return item, true
		}
	}
	return models.Resource{}, false
}
