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
	"testing"
	"time"
	"uuid"

	"github.com/ks-tool/vpn-admin/models"
	"github.com/ks-tool/vpn-admin/storage"
)

// The agent re-encodes a spec it owns, a peer's published public key for one.
// A resync that reads that as a change pushes the admin's older copy back, and
// every resync bounces the resource to a new generation.
func TestSyncDoesNotPushReencodedPeerSpec(t *testing.T) {
	svc, server, agent := newTestServerWithAgent(t)
	agent.awg = true
	ready := models.ResourceStatus{ObservedGeneration: 1, Phase: models.ResourceReady}
	interfaceResource := models.Resource{ID: uuid.New().String(), ServerID: server.ID.String(), APIVersion: "awg.ks-tool.dev/v1", Kind: "Interface", Name: "awg0", Generation: 1, Spec: json.RawMessage(`{"iface":"awg0","addr":"10.0.0.1/24"}`), Status: ready}
	peer := models.Resource{
		ID: uuid.New().String(), ServerID: server.ID.String(), APIVersion: "awg.ks-tool.dev/v1", Kind: "Peer", Name: "tunnel-exit", Generation: 3,
		Spec: json.RawMessage(`{"name":"Tunnel peer","interfaceRef":"` + interfaceResource.ID + `","publicKey":"remote-key","allowedIPs":["0.0.0.0/0"]}`), Status: ready,
	}
	for _, item := range []models.Resource{interfaceResource, peer} {
		if err := svc.saveProviderResource(server.ID.String(), item); err != nil {
			t.Fatal(err)
		}
		agent.resources[item.Kind+"/"+item.Name] = item
	}
	reencoded := peer
	reencoded.Spec = json.RawMessage(`{ "allowedIPs": [ "0.0.0.0/0" ], "publicKey": "remote-key", "interfaceRef": "` + interfaceResource.ID + `", "name": "Tunnel peer" }`)
	agent.resources["Peer/"+peer.Name] = reencoded

	if err := svc.SyncServer(server.ID.String()); err != nil {
		t.Fatal(err)
	}
	if len(agent.putSpecs) != 0 {
		t.Fatalf("a re-encoded spec was pushed back: %s", agent.putSpecs)
	}

	edited := reencoded
	edited.Spec = json.RawMessage(`{"name":"Tunnel peer","interfaceRef":"` + interfaceResource.ID + `","publicKey":"remote-key","allowedIPs":["10.9.0.0/24"]}`)
	agent.resources["Peer/"+peer.Name] = edited
	if err := svc.SyncServer(server.ID.String()); err != nil {
		t.Fatal(err)
	}
	if len(agent.putSpecs) != 1 || string(agent.putSpecs[0]) != string(peer.Spec) {
		t.Fatalf("a changed spec was not replaced by the desired one: %s", agent.putSpecs)
	}
}

// A tunnel is adopted interface first, then its peers. One slow resource must
// not use up the wait the ones after it still need.
func TestWaitProviderResourcesReadyGivesEachResourceItsOwnBudget(t *testing.T) {
	svc, server, agent := newTestServerWithAgent(t)
	previous := resourceReadyTimeout
	resourceReadyTimeout = 600 * time.Millisecond
	t.Cleanup(func() { resourceReadyTimeout = previous })
	var waiting []models.Resource
	for index, name := range []string{"slow-a", "slow-b"} {
		resource := models.Resource{Kind: "Peer", Name: name, Generation: 1, Status: models.ResourceStatus{Phase: models.ResourcePending}}
		agent.resources["Peer/"+name] = resource
		waiting = append(waiting, resource)
		// Each turns ready after two thirds of one budget, so the two together
		// need more than a single shared one.
		time.AfterFunc(time.Duration(index+1)*resourceReadyTimeout*2/3, func() {
			agent.mu.Lock()
			agent.resources["Peer/"+name] = models.Resource{Kind: "Peer", Name: name, Generation: 1, Status: models.ResourceStatus{ObservedGeneration: 1, Phase: models.ResourceReady}}
			agent.mu.Unlock()
		})
	}
	if err := svc.waitProviderResourcesReady(server.ID.String(), "awg", waiting); err != nil {
		t.Fatalf("resources that each reconcile within a budget timed out: %v", err)
	}
}

// A tunnel migrated from v1 keeps a peer on each side as a Peer resource next
// to its link. Deleting the link takes the peers with it; a client peer on the
// same interface stays.
func TestDeletingMigratedTunnelRemovesItsPeers(t *testing.T) {
	svc := newTestService(t)
	serverA, agentA := newLinkTestServer(t, svc, "a")
	serverB, agentB := newLinkTestServer(t, svc, "b")
	agentA.awg, agentB.awg = true, true
	const api = "awg.ks-tool.dev/v1"
	keyA, keyB := resourceTestKey(t), resourceTestKey(t)
	publicA, publicB := resourceTestPublicKey(keyA), resourceTestPublicKey(keyB)
	ready := models.ResourceStatus{ObservedGeneration: 1, Phase: models.ResourceReady}
	interfaceA := models.Resource{
		ID: uuid.New().String(), ServerID: serverA.ID.String(), APIVersion: api, Kind: "Interface", Name: "awg0", Generation: 1,
		Spec: json.RawMessage(`{"iface":"awg0","addr":"10.0.0.1/24"}`), Status: models.ResourceStatus{ObservedGeneration: 1, Phase: models.ResourceReady, Provider: json.RawMessage(`{"publicKey":"` + publicA + `"}`)},
	}
	// The remote interface's key is known from the status its provider published.
	interfaceB := models.Resource{
		ID: uuid.New().String(), ServerID: serverB.ID.String(), APIVersion: api, Kind: "Interface", Name: "awg0", Generation: 1,
		Spec: json.RawMessage(`{"iface":"awg0","addr":"10.0.0.1/24"}`), Status: models.ResourceStatus{ObservedGeneration: 1, Phase: models.ResourceReady, Provider: json.RawMessage(`{"publicKey":"` + publicB + `"}`)},
	}
	tunnelPeerA := models.Resource{ID: uuid.New().String(), ServerID: serverA.ID.String(), APIVersion: api, Kind: "Peer", Name: "tunnel-" + interfaceA.ID, Generation: 1, Status: ready,
		Spec: json.RawMessage(`{"name":"Tunnel peer","interfaceRef":"` + interfaceA.ID + `","publicKey":"` + publicB + `","allowedIPs":["0.0.0.0/0"]}`)}
	tunnelPeerB := models.Resource{ID: uuid.New().String(), ServerID: serverB.ID.String(), APIVersion: api, Kind: "Peer", Name: "tunnel-" + interfaceB.ID, Generation: 1, Status: ready,
		Spec: json.RawMessage(`{"name":"Tunnel peer","interfaceRef":"` + interfaceB.ID + `","publicKey":"` + publicA + `","allowedIPs":["10.0.0.0/24"]}`)}
	clientPeer := models.Resource{ID: uuid.New().String(), ServerID: serverA.ID.String(), APIVersion: api, Kind: "Peer", Name: "alice-laptop", Generation: 1, Status: ready,
		Spec: json.RawMessage(`{"name":"laptop","interfaceRef":"` + interfaceA.ID + `","publicKey":"client-key","allowedIPs":["10.0.0.2/32"]}`)}
	for _, item := range []struct {
		resource models.Resource
		agent    *fakeAgentTLS
	}{{interfaceA, agentA}, {tunnelPeerA, agentA}, {clientPeer, agentA}, {interfaceB, agentB}, {tunnelPeerB, agentB}} {
		if err := svc.saveProviderResource(item.resource.ServerID, item.resource); err != nil {
			t.Fatal(err)
		}
		item.agent.resources[item.resource.Kind+"/"+item.resource.Name] = item.resource
	}
	if err := svc.store.Secrets().Set(&models.ResourceSecret{ResourceID: interfaceB.ID, ServerID: serverB.ID.String(), PrivateKey: keyB.String()}); err != nil {
		t.Fatal(err)
	}
	if err := svc.store.Secrets().Set(&models.ResourceSecret{ResourceID: tunnelPeerA.ID, ServerID: serverA.ID.String(), PresharedKey: "tunnel-psk"}); err != nil {
		t.Fatal(err)
	}
	endpoint := func(serverID, resourceID string, address string) models.LinkEndpoint {
		return models.LinkEndpoint{ServerID: serverID, ResourceID: resourceID, APIVersion: api, Kind: "Interface", Name: "awg0", Port: "tunnel", Address: address}
	}
	link := &models.Link{
		ID: uuid.New().String(), Kind: "awg", Generation: 1, Spec: json.RawMessage(`{}`),
		Source: endpoint(serverA.ID.String(), interfaceA.ID, serverA.SSH.Host), Target: endpoint(serverB.ID.String(), interfaceB.ID, serverB.SSH.Host),
		Status: models.LinkStatus{ObservedGeneration: 1, Phase: models.LinkReady},
	}
	if err := svc.store.Links().Set(link); err != nil {
		t.Fatal(err)
	}

	if err := svc.DeleteProviderLink(link.ID); err != nil {
		t.Fatalf("DeleteProviderLink: %v", err)
	}
	if _, err := svc.store.Links().Get(link.ID); !storage.IsNotFound(err) {
		t.Fatalf("link survived deletion: %v", err)
	}
	for _, removed := range []struct {
		resource models.Resource
		agent    *fakeAgentTLS
	}{{tunnelPeerA, agentA}, {tunnelPeerB, agentB}} {
		if _, exists := removed.agent.resources["Peer/"+removed.resource.Name]; exists {
			t.Fatalf("tunnel peer %q stayed on the agent after its link was deleted", removed.resource.Name)
		}
		serverID, _ := uuid.Parse(removed.resource.ServerID)
		if _, err := svc.store.Resources(serverID).Get(removed.resource.ID); !storage.IsNotFound(err) {
			t.Fatalf("tunnel peer %q stayed in the admin database: %v", removed.resource.Name, err)
		}
		if _, err := svc.store.Secrets().Get(removed.resource.ID); !storage.IsNotFound(err) {
			t.Fatalf("secret of tunnel peer %q survived: %v", removed.resource.Name, err)
		}
	}
	for _, kept := range []struct {
		key   string
		agent *fakeAgentTLS
	}{{"Interface/awg0", agentA}, {"Peer/" + clientPeer.Name, agentA}, {"Interface/awg0", agentB}} {
		if _, exists := kept.agent.resources[kept.key]; !exists {
			t.Fatalf("%s was removed with the link", kept.key)
		}
	}
}

// The admin holds private keys only to hand them over during migration. It
// never reads them back to learn a peer's key: a tunnel peer is found by the
// key the agent published, or not at all.
func TestTunnelPeersAreNotMatchedByTheStoredPrivateKey(t *testing.T) {
	svc := newTestService(t)
	serverA, agentA := newLinkTestServer(t, svc, "a")
	serverB, agentB := newLinkTestServer(t, svc, "b")
	agentA.awg, agentB.awg = true, true
	const api = "awg.ks-tool.dev/v1"
	key := resourceTestKey(t)
	ready := models.ResourceStatus{ObservedGeneration: 1, Phase: models.ResourceReady}
	interfaceA := models.Resource{ID: uuid.New().String(), ServerID: serverA.ID.String(), APIVersion: api, Kind: "Interface", Name: "awg0", Status: ready}
	interfaceB := models.Resource{ID: uuid.New().String(), ServerID: serverB.ID.String(), APIVersion: api, Kind: "Interface", Name: "awg0", Status: ready}
	tunnelPeer := models.Resource{ID: uuid.New().String(), ServerID: serverA.ID.String(), APIVersion: api, Kind: "Peer", Name: "tunnel-" + interfaceA.ID, Status: ready,
		Spec: json.RawMessage(`{"name":"Tunnel peer","interfaceRef":"` + interfaceA.ID + `","publicKey":"` + key.public + `","allowedIPs":["0.0.0.0/0"]}`)}
	for _, item := range []struct {
		resource models.Resource
		agent    *fakeAgentTLS
	}{{interfaceA, agentA}, {tunnelPeer, agentA}, {interfaceB, agentB}} {
		if err := svc.saveProviderResource(item.resource.ServerID, item.resource); err != nil {
			t.Fatal(err)
		}
		item.agent.resources[item.resource.Kind+"/"+item.resource.Name] = item.resource
	}
	if err := svc.store.Secrets().Set(&models.ResourceSecret{ResourceID: interfaceB.ID, ServerID: serverB.ID.String(), PrivateKey: key.String()}); err != nil {
		t.Fatal(err)
	}
	endpoint := models.LinkEndpoint{ServerID: serverB.ID.String(), ResourceID: interfaceB.ID, APIVersion: api, Kind: "Interface", Name: "awg0"}
	peers, err := svc.tunnelPeerResources(models.LinkEndpoint{ServerID: serverA.ID.String(), ResourceID: interfaceA.ID, APIVersion: api}, endpoint)
	if err != nil || len(peers) != 0 {
		t.Fatalf("a peer was matched through the stored private key: %+v, %v", peers, err)
	}
}
