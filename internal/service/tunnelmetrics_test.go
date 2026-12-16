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
	"errors"
	"testing"
	"uuid"

	"github.com/ks-tool/vpn-admin/internal/agentclient"
	"github.com/ks-tool/vpn-admin/models"
)

// A tunnel's latency is the latency of the peer its provider reports under the
// link's ID, whatever the provider or the key of the other side.
func TestGetTunnelMetricsMatchesPeerByLink(t *testing.T) {
	svc := newTestService(t)
	sourceServer, sourceAgent := newLinkTestServer(t, svc, "a")
	targetServer, _ := newLinkTestServer(t, svc, "b")
	source := models.Resource{ID: uuid.New().String(), ServerID: sourceServer.ID.String(), APIVersion: "test/v1", Kind: "Interface", Name: "office", Spec: []byte(`{}`)}
	target := models.Resource{ID: uuid.New().String(), ServerID: targetServer.ID.String(), APIVersion: "test/v1", Kind: "Interface", Name: "office", Spec: []byte(`{}`)}
	for _, resource := range []models.Resource{source, target} {
		if err := svc.saveProviderResource(resource.ServerID, resource); err != nil {
			t.Fatal(err)
		}
	}
	connection, err := svc.CreateProviderLink(source.ID, target.ID)
	if err != nil {
		t.Fatal(err)
	}
	p95, other := 87.5, 12.5
	sourceAgent.metrics["Interface/office"] = models.ResourceMetrics{Peers: []models.PeerMetrics{
		{Name: "alice", LatencyP95Ms: &other},
		{Link: connection.ID, LatencyP95Ms: &p95},
	}}
	sourceAgent.histories["Interface/office"] = models.ResourceMetricsHistory{Peers: []models.PeerMetricsHistory{{Link: connection.ID}}}
	metrics, err := svc.GetTunnelMetrics()
	if err != nil {
		t.Fatal(err)
	}
	if len(metrics) != 1 || metrics[0].ConnectionID != "link:"+connection.ID || metrics[0].LatencyP95Ms == nil || *metrics[0].LatencyP95Ms != p95 {
		t.Fatalf("unexpected tunnel metrics: %+v", metrics)
	}
	history, err := svc.GetServerInterfaceMetricsHistory(sourceServer.ID.String(), source.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(history.Peers) != 1 || history.Peers[0].Link != connection.ID {
		t.Fatalf("unexpected peer history: %+v", history)
	}
	report, err := svc.GetServerInterfaceMetrics(sourceServer.ID.String(), source.ID)
	if err != nil || len(report.Peers) != 2 || report.Peers[0].Name != "alice" || report.Peers[1].Link != connection.ID {
		t.Fatalf("unexpected interface metrics: %+v, %v", report, err)
	}
}

// A provider that keeps no metrics makes the metric an error, not a match.
func TestGetTunnelMetricsReportsProviderWithoutMetrics(t *testing.T) {
	svc := newTestService(t)
	sourceServer, _ := newLinkTestServer(t, svc, "a")
	targetServer, _ := newLinkTestServer(t, svc, "b")
	source := models.Resource{ID: uuid.New().String(), ServerID: sourceServer.ID.String(), APIVersion: "test/v1", Kind: "Interface", Name: "office", Spec: []byte(`{}`)}
	target := models.Resource{ID: uuid.New().String(), ServerID: targetServer.ID.String(), APIVersion: "test/v1", Kind: "Interface", Name: "office", Spec: []byte(`{}`)}
	for _, resource := range []models.Resource{source, target} {
		if err := svc.saveProviderResource(resource.ServerID, resource); err != nil {
			t.Fatal(err)
		}
	}
	connection, err := svc.CreateProviderLink(source.ID, target.ID)
	if err != nil {
		t.Fatal(err)
	}
	metrics, err := svc.GetTunnelMetrics()
	if err != nil {
		t.Fatal(err)
	}
	if len(metrics) != 1 || metrics[0].ConnectionID != "link:"+connection.ID || metrics[0].LatencyP95Ms != nil || len(metrics[0].Error) == 0 {
		t.Fatalf("unexpected tunnel metrics: %+v", metrics)
	}
	if _, err := svc.GetServerInterfaceMetrics(sourceServer.ID.String(), source.ID); errors.As(err, new(*agentclient.NotFoundError)) == false {
		t.Fatalf("metrics of a provider without them = %v", err)
	}
}
