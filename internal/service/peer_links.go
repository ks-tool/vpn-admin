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
)

// deleteMigratedTunnelPeers removes the Peer resources a tunnel migrated from
// v1 left beside its link: on each side, the peer to the other side's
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
			if err := s.DeleteProviderResource(end.local.ServerID, providerFromAPIVersion(end.local.APIVersion), peer.Kind, peer.Name); err != nil {
				failures = append(failures, fmt.Errorf("remove tunnel peer %q on server %s: %w", peer.Name, end.local.ServerID, err))
			}
		}
	}
	return errors.Join(failures...)
}

// tunnelPeerResources lists the Peer resources of local's interface, on the
// link's provider, whose key is the remote interface's: the ones the link
// between the two owned. It reports nothing where the remote key is not known.
func (s *Service) tunnelPeerResources(local, remote models.LinkEndpoint) ([]models.Resource, error) {
	localResources, err := s.localProviderResources(local.ServerID)
	if err != nil {
		return nil, err
	}
	provider := providerFromAPIVersion(local.APIVersion)
	candidates := make([]models.Resource, 0, 1)
	for _, item := range localResources {
		if item.Kind != "Peer" || item.Status.Phase == models.ResourceDeleting || providerFromAPIVersion(item.APIVersion) != provider {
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

// interfacePublicKey reports the public key of an Interface resource as its
// provider published it: from the admin's copy of the status or, when that
// predates the first reconcile, straight from the agent. The admin never
// derives it from the private key it holds for migration. An empty key means
// it is not known.
func (s *Service) interfacePublicKey(serverID, resourceID string) (string, error) {
	resources, err := s.localProviderResources(serverID)
	if err != nil {
		return "", err
	}
	var item *models.Resource
	for index := range resources {
		if resources[index].ID == resourceID && resources[index].Kind == "Interface" {
			item = &resources[index]
		}
	}
	if item == nil {
		return "", nil
	}
	if key := publishedPublicKey(item.Status.Provider); len(key) > 0 {
		return key, nil
	}
	status, err := s.GetProviderResourceStatus(serverID, providerFromAPIVersion(item.APIVersion), item.Kind, item.Name)
	if err != nil {
		return "", err
	}
	return publishedPublicKey(status.Provider), nil
}

// publishedPublicKey reads the public key out of a provider's status.
func publishedPublicKey(status json.RawMessage) string {
	var providerStatus struct {
		PublicKey string `json:"publicKey"`
	}
	_ = json.Unmarshal(status, &providerStatus)
	return providerStatus.PublicKey
}
