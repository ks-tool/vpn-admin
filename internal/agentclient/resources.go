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

package agentclient

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"

	"github.com/ks-tool/vpn-admin/models"
)

func (c *Client) Manifest(ctx context.Context) (*models.Manifest, error) {
	var manifest models.Manifest
	if err := c.resourceRequest(ctx, http.MethodGet, "/v2/manifest", nil, &manifest); err != nil {
		return nil, err
	}
	if manifest.ProtocolVersion != models.ProtocolVersion {
		return nil, fmt.Errorf("unsupported agent protocol %q; upgrade agent and providers to %s", manifest.ProtocolVersion, models.ProtocolVersion)
	}
	return &manifest, nil
}

func (c *Client) ProviderSchema(ctx context.Context, provider string) (*models.ProviderDefinition, error) {
	var definition models.ProviderDefinition
	path := "/v2/providers/" + url.PathEscape(provider) + "/schema"
	if err := c.resourceRequest(ctx, http.MethodGet, path, nil, &definition); err != nil {
		return nil, err
	}
	return &definition, nil
}

func (c *Client) ListResources(ctx context.Context, provider string) ([]models.Resource, error) {
	var resources []models.Resource
	path := "/v2/providers/" + url.PathEscape(provider) + "/resources"
	if err := c.resourceRequest(ctx, http.MethodGet, path, nil, &resources); err != nil {
		return nil, err
	}
	return resources, nil
}

func (c *Client) PutResource(ctx context.Context, provider, kind, name string, resource models.Resource) (*models.Resource, error) {
	var result models.Resource
	path := resourcePath(provider, kind, name)
	if err := c.resourceRequest(ctx, http.MethodPut, path, resource, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

func (c *Client) DeleteResource(ctx context.Context, provider, kind, name string) error {
	return c.resourceRequest(ctx, http.MethodDelete, resourcePath(provider, kind, name), nil, nil)
}

func (c *Client) ResourceStatus(ctx context.Context, provider, kind, name string) (*models.ResourceStatus, error) {
	var status models.ResourceStatus
	path := resourcePath(provider, kind, name) + "/status"
	if err := c.resourceRequest(ctx, http.MethodGet, path, nil, &status); err != nil {
		return nil, err
	}
	return &status, nil
}

func (c *Client) RunResourceAction(ctx context.Context, provider, kind, name, action string, arguments json.RawMessage) (*models.ActionResult, error) {
	var result models.ActionResult
	path := resourcePath(provider, kind, name) + "/actions/" + url.PathEscape(action)
	request := models.ActionRequest{Arguments: arguments}
	if err := c.resourceRequest(ctx, http.MethodPost, path, request, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// NotFoundError reports that the agent has no metrics for a resource: the
// provider keeps none, or the resource is not there.
type NotFoundError struct {
	Resource string
}

func (e *NotFoundError) Error() string {
	return fmt.Sprintf("no metrics for %s on agent", e.Resource)
}

// ResourceMetrics fetches the metrics a provider keeps for one of its
// resources, in the shape every provider shares.
func (c *Client) ResourceMetrics(ctx context.Context, provider, kind, name string) (*models.ResourceMetrics, error) {
	var report models.ResourceMetrics
	if err := c.metricsRequest(ctx, provider, kind, name, "/metrics", &report); err != nil {
		return nil, err
	}
	return &report, nil
}

// ResourceMetricsHistory fetches the retained samples of the same resource.
func (c *Client) ResourceMetricsHistory(ctx context.Context, provider, kind, name string) (*models.ResourceMetricsHistory, error) {
	var report models.ResourceMetricsHistory
	if err := c.metricsRequest(ctx, provider, kind, name, "/metrics/history", &report); err != nil {
		return nil, err
	}
	return &report, nil
}

func (c *Client) metricsRequest(ctx context.Context, provider, kind, name, suffix string, output any) error {
	err := c.resourceRequest(ctx, http.MethodGet, resourcePath(provider, kind, name)+suffix, nil, output)
	var failure *HTTPError
	if errors.As(err, &failure) && failure.StatusCode == http.StatusNotFound {
		return &NotFoundError{Resource: kind + "/" + name}
	}
	return err
}

func resourcePath(provider, kind, name string) string {
	return "/v2/providers/" + url.PathEscape(provider) + "/resources/" + url.PathEscape(kind) + "/" + url.PathEscape(name)
}

func (c *Client) resourceRequest(ctx context.Context, method, path string, input, output any) error {
	var body *bytes.Reader
	if input == nil {
		body = bytes.NewReader(nil)
	} else {
		data, err := json.Marshal(input)
		if err != nil {
			return err
		}
		body = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if method == http.MethodPut || method == http.MethodDelete {
		markIdempotent(req)
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("%s %s: %w", method, path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return responseError(resp)
	}
	if output == nil || resp.StatusCode == http.StatusNoContent {
		return nil
	}
	if err := json.NewDecoder(resp.Body).Decode(output); err != nil {
		return fmt.Errorf("decode %s %s: %w", method, path, err)
	}
	return nil
}

func (c *Client) PrepareLink(ctx context.Context, provider string, request models.LinkRequest) (*models.LinkOffer, error) {
	var offer models.LinkOffer
	path := "/v2/providers/" + url.PathEscape(provider) + "/links/prepare"
	if err := c.resourceRequest(ctx, http.MethodPost, path, request, &offer); err != nil {
		return nil, err
	}
	return &offer, nil
}

func (c *Client) CommitLink(ctx context.Context, provider string, request models.LinkRequest) error {
	path := "/v2/providers/" + url.PathEscape(provider) + "/links/commit"
	return c.resourceRequest(ctx, http.MethodPost, path, request, nil)
}

func (c *Client) DeleteLink(ctx context.Context, provider string, request models.LinkRequest) error {
	path := "/v2/providers/" + url.PathEscape(provider) + "/links/delete"
	return c.resourceRequest(ctx, http.MethodPost, path, request, nil)
}
