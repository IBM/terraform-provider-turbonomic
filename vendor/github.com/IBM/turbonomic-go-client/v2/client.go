// Copyright (c) IBM Corporation
// SPDX-License-Identifier: Apache-2.0

// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//      http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS-IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

// Package v2 provides a wrapper around the auto-generated Turbonomic API client
// with authentication, session management, and backward compatibility.
package v2

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net/http"
	"net/http/cookiejar"
	"strings"
	"time"

	"github.com/IBM/turbonomic-go-client/api/generated"
	"github.com/IBM/turbonomic-go-client/logging"
)

// headerTransport is an http.RoundTripper that injects static headers (such as
// Authorization bearer tokens and User-Agent) into every outgoing request.
type headerTransport struct {
	wrapped http.RoundTripper
	headers map[string]string
}

func (t *headerTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	r := req.Clone(req.Context())
	for k, v := range t.headers {
		r.Header.Set(k, v)
	}
	wrapped := t.wrapped
	if wrapped == nil {
		wrapped = http.DefaultTransport
	}
	return wrapped.RoundTrip(r)
}

// ClientParameters holds the configuration required to create a Turbonomic API client.
type ClientParameters struct {
	Hostname   string
	Username   string
	Password   string
	OAuthCreds OAuthCreds
	Skipverify bool
	ApiInfo    ApiInfo
}

// OAuthCreds holds the OAuth 2.0 client credentials used for authentication.
type OAuthCreds struct {
	ClientId     string
	ClientSecret string
	Role         string
}

// ApiInfo carries metadata about the calling application, sent as the User-Agent header.
type ApiInfo struct {
	ApiOrigin string
	Version   string
}

// Client wraps the generated Turbonomic API client with authentication and
// session management.
type Client struct {
	// Generated API client
	api *generated.Client

	// HTTP client with cookie jar for session management
	httpClient *http.Client

	// Configuration
	baseURL string
	apiInfo ApiInfo
	logger  logging.LoggerCustom
	ctx     context.Context
}

// NewClient creates an authenticated Turbonomic API client. It establishes a
// session using the credentials in params, then returns a Client ready to make
// API calls. For OAuth flows, every subsequent request automatically carries
// the bearer token via the HTTP transport.
func NewClient(params *ClientParameters) (*Client, error) {
	if params == nil {
		return nil, fmt.Errorf("client parameters cannot be nil")
	}

	logConfig := logging.SetLogConfig(nil)

	jar, err := cookiejar.New(nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create cookie jar: %w", err)
	}

	if params.Skipverify {
		logConfig.Logger.Info(logConfig.Ctx, "WARNING: TLS certificate verification is disabled; credentials may be exposed to a man-in-the-middle")
	}

	httpClient := &http.Client{
		Jar:     jar,
		Timeout: 60 * time.Second,
		// Never follow a redirect away from HTTPS, which would resend credentials in clear text.
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if req.URL.Scheme != "https" {
				return errors.New("refusing to follow redirect to non-HTTPS URL")
			}
			if len(via) >= 10 {
				return errors.New("stopped after 10 redirects")
			}
			return nil
		},
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{
				InsecureSkipVerify: params.Skipverify,
			},
		},
	}

	hostname := strings.TrimPrefix(params.Hostname, "https://")
	hostname = strings.TrimPrefix(hostname, "http://")
	hostname = strings.TrimRight(hostname, "/")
	baseURL := fmt.Sprintf("https://%s/api/v3", hostname)

	token, err := authenticate(httpClient, baseURL, params, logConfig)
	if err != nil {
		return nil, fmt.Errorf("authentication failed: %w", err)
	}

	headers := make(map[string]string)
	if token != "" {
		headers["Authorization"] = "Bearer " + token
	} else {
		logConfig.Logger.Debug(logConfig.Ctx, "token is empty, skipping bearer transport configuration")
	}
	if params.ApiInfo.ApiOrigin != "" {
		headers["User-Agent"] = params.ApiInfo.ApiOrigin + "/" + params.ApiInfo.Version
	}
	if len(headers) > 0 {
		httpClient.Transport = &headerTransport{
			wrapped: httpClient.Transport,
			headers: headers,
		}
	}

	apiClient, err := generated.NewClient(baseURL, generated.WithHTTPClient(httpClient))
	if err != nil {
		return nil, fmt.Errorf("failed to create API client: %w", err)
	}

	client := &Client{
		api:        apiClient,
		httpClient: httpClient,
		baseURL:    baseURL,
		apiInfo:    params.ApiInfo,
		logger:     logConfig.Logger,
		ctx:        logConfig.Ctx,
	}

	return client, nil
}

// NewClientWithHTTPClient creates a Turbonomic API client that reuses an
// already-authenticated http.Client. The caller is responsible for ensuring
// the provided client carries the necessary credentials (e.g. a bearer token
// transport or a session cookie jar).
func NewClientWithHTTPClient(httpClient *http.Client, hostname string, apiInfo ApiInfo) (*Client, error) {
	if httpClient == nil {
		return nil, fmt.Errorf("HTTP client cannot be nil")
	}

	logConfig := logging.SetLogConfig(nil)

	if apiInfo.ApiOrigin != "" {
		httpClient.Transport = &headerTransport{
			wrapped: httpClient.Transport,
			headers: map[string]string{
				"User-Agent": apiInfo.ApiOrigin + "/" + apiInfo.Version,
			},
		}
	}

	h := strings.TrimPrefix(hostname, "https://")
	h = strings.TrimPrefix(h, "http://")
	h = strings.TrimRight(h, "/")
	baseURL := fmt.Sprintf("https://%s/api/v3", h)

	apiClient, err := generated.NewClient(baseURL, generated.WithHTTPClient(httpClient))
	if err != nil {
		return nil, fmt.Errorf("failed to create API client: %w", err)
	}

	client := &Client{
		api:        apiClient,
		httpClient: httpClient,
		baseURL:    baseURL,
		apiInfo:    apiInfo,
		logger:     logConfig.Logger,
		ctx:        logConfig.Ctx,
	}

	return client, nil
}

// GetAPIClient returns the underlying generated API client for direct access to
// API methods not yet wrapped by this package.
func (c *Client) GetAPIClient() *generated.Client {
	return c.api
}

// GetHTTPClient returns the underlying HTTP client
func (c *Client) GetHTTPClient() *http.Client {
	return c.httpClient
}

// GetBaseURL returns the base URL of the API
func (c *Client) GetBaseURL() string {
	return c.baseURL
}

// GetContext returns the client context
func (c *Client) GetContext() context.Context {
	return c.ctx
}
