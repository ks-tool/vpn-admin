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

import "time"

// ResourceMetrics is the provider-neutral metrics report for one resource,
// usually an Interface: the JSON the agent serves from a resource's
// /metrics. Every entry belongs to a Peer resource or to the Link that
// created it, so the admin never interprets a provider's keys.
type ResourceMetrics struct {
	Peers []PeerMetrics `json:"peers"`
}

type PeerMetrics struct {
	// Peer is the Peer resource ID when the entry is a user peer.
	Peer string `json:"peer,omitempty"`
	// Link is the Link ID when the entry belongs to a committed link.
	Link         string    `json:"link,omitempty"`
	Name         string    `json:"name,omitempty"`
	Key          string    `json:"key,omitempty"`
	RxBytes      uint64    `json:"rx"`
	TxBytes      uint64    `json:"tx"`
	LastSeen     time.Time `json:"lastSeen"`
	Online       bool      `json:"online"`
	LatencyP95Ms *float64  `json:"latencyP95Ms,omitempty"`
}

// ResourceMetricsHistory is the retained per-peer sample history of one resource.
type ResourceMetricsHistory struct {
	Peers []PeerMetricsHistory `json:"peers"`
}

type PeerMetricsHistory struct {
	Peer   string             `json:"peer,omitempty"`
	Link   string             `json:"link,omitempty"`
	Name   string             `json:"name,omitempty"`
	Key    string             `json:"key,omitempty"`
	Points []PeerMetricsPoint `json:"points"`
}

// PeerMetricsPoint is one retained sample. RxBytes and TxBytes are cumulative
// counters; LastSeen is the peer's last activity at that sample.
type PeerMetricsPoint struct {
	Timestamp time.Time `json:"timestamp"`
	RxBytes   uint64    `json:"rx"`
	TxBytes   uint64    `json:"tx"`
	LastSeen  time.Time `json:"lastSeen"`
}
