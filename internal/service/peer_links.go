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
	"errors"
	"fmt"

	"github.com/ks-tool/vpn-admin/models"
	"github.com/ks-tool/vpn-admin/storage"
	awgmodels "github.com/ks-tool/vpn-agent/v2/providers/awg/models"
)

// deleteMigratedTunnelPeers removes the AWG Peer resources a tunnel migrated
// from v1 left beside its link: on each side, the peer to the other side's
// interface. The link owned both. Without it each is an ordinary peer, and the
// entry's routes the whole internet to the former exit.
func (s *Service) deleteMigratedTunnelPeers(link *models.Link) error {
	var failures []error
	for _, end := range []struct{ local, remote models.LinkEndpoint }{{link.Source, link.Target}, {link.Target, link.Source}} {
		peers, err := s.tunnelPeerResources(end.local, end.remote)
		if err != nil {
			failures = append(failures, err)
			continue
		}
		for _, peer := range peers {
			if err := s.DeleteProviderResource(end.local.ServerID, "awg", peer.Kind, peer.Name); err != nil {
				failures = append(failures, fmt.Errorf("remove tunnel peer %q on server %s: %w", peer.Name, end.local.ServerID, err))
			}
		}
	}
	return errors.Join(failures...)
}

// tunnelPeerResources lists the AWG Peer resources of local's interface whose
// key is the remote interface's, which are the ones the link between the two
// owned. It reports nothing where the remote key is not known to the admin.
func (s *Service) tunnelPeerResources(local, remote models.LinkEndpoint) ([]models.Resource, error) {
	localResources, err := s.localProviderResources(local.ServerID)
	if err != nil {
		return nil, err
	}
	candidates := make([]models.Resource, 0, 1)
	for _, item := range localResources {
		if item.Kind != "Peer" || item.Status.Phase == models.ResourceDeleting || providerFromAPIVersion(item.APIVersion) != "awg" {
			continue
		}
		var spec struct {
			InterfaceRef string `json:"interfaceRef"`
		}
		if json.Unmarshal(item.Spec, &spec) == nil && spec.InterfaceRef == local.ResourceID {
			candidates = append(candidates, item)
		}
	}
	if len(candidates) == 0 {
		return nil, nil
	}
	key, err := s.interfacePublicKey(remote.ServerID, remote.ResourceID)
	if err != nil || len(key) == 0 {
		return nil, err
	}
	peers := make([]models.Resource, 0, 1)
	for _, item := range candidates {
		var spec struct {
			PublicKey string `json:"publicKey"`
		}
		if json.Unmarshal(item.Spec, &spec) == nil && spec.PublicKey == key {
			peers = append(peers, item)
		}
	}
	return peers, nil
}

// interfacePublicKey reports the public key of an Interface resource as the
// agent last published it, or else derived from the private key the admin
// imported for it. An empty key means neither is known.
func (s *Service) interfacePublicKey(serverID, resourceID string) (string, error) {
	resources, err := s.localProviderResources(serverID)
	if err != nil {
		return "", err
	}
	known := false
	for _, item := range resources {
		if item.ID != resourceID || item.Kind != "Interface" {
			continue
		}
		known = true
		var status struct {
			PublicKey string `json:"publicKey"`
		}
		if json.Unmarshal(item.Status.Provider, &status) == nil && len(status.PublicKey) > 0 {
			return status.PublicKey, nil
		}
	}
	if !known {
		return "", nil
	}
	secret, err := s.store.Secrets().Get(resourceID)
	if err != nil {
		if storage.IsNotFound(err) {
			return "", nil
		}
		return "", err
	}
	if len(secret.PrivateKey) == 0 {
		return "", nil
	}
	key, err := awgmodels.ParseKey(secret.PrivateKey)
	if err != nil {
		return "", err
	}
	public := key.PublicKey()
	return public.String(), nil
}
