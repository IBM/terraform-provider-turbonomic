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

package v2

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/IBM/turbonomic-go-client/logging"
)

type oAuthResp struct {
	AccessToken string `json:"access_token"`
	Scope       string `json:"scope"`
	TokenType   string `json:"token_type"`
	ExpiresIn   int    `json:"expires_in"`
}

// authenticate performs authentication with the Turbonomic API.
// For OAuth flows it returns the bearer token; for username/password flows it
// returns an empty string because the server issues a session cookie instead.
func authenticate(httpClient *http.Client, baseURL string, params *ClientParameters, logConfig logging.LoggerConfig) (string, error) {
	if params.Username != "" && params.Password != "" {
		return "", authenticateWithPassword(httpClient, baseURL, params, logConfig)
	} else if params.OAuthCreds.ClientId != "" && params.OAuthCreds.ClientSecret != "" {
		return authenticateWithOAuth(httpClient, baseURL, params, logConfig)
	}
	return "", fmt.Errorf("no valid authentication credentials provided")
}

// authenticateWithPassword authenticates using a username and password.
// The request body is form-encoded and the server responds with a session cookie.
func authenticateWithPassword(httpClient *http.Client, baseURL string, params *ClientParameters, logConfig logging.LoggerConfig) error {
	loginURL := strings.TrimSuffix(baseURL, "/api/v3") + "/api/v3/login"
	data := url.Values{}
	data.Set("username", params.Username)
	data.Set("password", params.Password)

	req, err := http.NewRequest("POST", loginURL, strings.NewReader(data.Encode()))
	if err != nil {
		return fmt.Errorf("failed to create login request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if params.ApiInfo.ApiOrigin != "" {
		req.Header.Set("User-Agent", params.ApiInfo.ApiOrigin+"/"+params.ApiInfo.Version)
	}

	logConfig.Logger.Debug(logConfig.Ctx, "attempting username/password authentication", "url", loginURL)

	resp, err := httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("login request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("authentication failed with status %d: %s", resp.StatusCode, string(body))
	}

	logConfig.Logger.Info(logConfig.Ctx, "successfully authenticated with username/password")
	return nil
}

// authenticateWithOAuth authenticates using the OAuth 2.0 client credentials
// grant and returns the bearer token on success. It tries client_secret_basic
// first and falls back to client_secret_post only when the server responds with
// HTTP 401.
func authenticateWithOAuth(httpClient *http.Client, baseURL string, params *ClientParameters, logConfig logging.LoggerConfig) (string, error) {
	tokenURL := strings.TrimSuffix(baseURL, "/api/v3") + "/oauth2/token"

	token, err := authenticateOAuthBasic(httpClient, tokenURL, params, logConfig)
	if err == nil {
		return token, nil
	}

	logConfig.Logger.Debug(logConfig.Ctx, "client_secret_basic failed, trying client_secret_post", "error", err)
	return authenticateOAuthPost(httpClient, tokenURL, params, logConfig)
}

// authenticateOAuthBasic implements the client_secret_basic method: the client
// ID and secret are Base64-encoded in the Authorization header. The scope is
// sent as "role:<ROLE>" in the request body. Returns an error on any non-200
// response so the caller can decide whether to fall back to client_secret_post.
func authenticateOAuthBasic(httpClient *http.Client, tokenURL string, params *ClientParameters, logConfig logging.LoggerConfig) (string, error) {
	data := url.Values{}
	data.Set("grant_type", "client_credentials")
	data.Set("scope", "role:"+params.OAuthCreds.Role)

	req, err := http.NewRequest("POST", tokenURL, strings.NewReader(data.Encode()))
	if err != nil {
		return "", fmt.Errorf("failed to create OAuth request: %w", err)
	}
	auth := base64.StdEncoding.EncodeToString([]byte(params.OAuthCreds.ClientId + ":" + params.OAuthCreds.ClientSecret))
	req.Header.Set("Authorization", "Basic "+auth)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if params.ApiInfo.ApiOrigin != "" {
		req.Header.Set("User-Agent", params.ApiInfo.ApiOrigin+"/"+params.ApiInfo.Version)
	}

	logConfig.Logger.Debug(logConfig.Ctx, "attempting OAuth client_secret_basic authentication")

	resp, err := httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("OAuth request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return "", fmt.Errorf("OAuth authentication failed with status %d: %s", resp.StatusCode, string(body))
	}

	return decodeToken(resp, logConfig, "client_secret_basic")
}

// authenticateOAuthPost implements the client_secret_post method: the client ID
// and secret are included in the request body alongside the other parameters.
func authenticateOAuthPost(httpClient *http.Client, tokenURL string, params *ClientParameters, logConfig logging.LoggerConfig) (string, error) {
	data := url.Values{}
	data.Set("grant_type", "client_credentials")
	data.Set("client_id", params.OAuthCreds.ClientId)
	data.Set("client_secret", params.OAuthCreds.ClientSecret)
	data.Set("scope", "role:"+params.OAuthCreds.Role)

	req, err := http.NewRequest("POST", tokenURL, strings.NewReader(data.Encode()))
	if err != nil {
		return "", fmt.Errorf("failed to create OAuth request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if params.ApiInfo.ApiOrigin != "" {
		req.Header.Set("User-Agent", params.ApiInfo.ApiOrigin+"/"+params.ApiInfo.Version)
	}

	logConfig.Logger.Debug(logConfig.Ctx, "attempting OAuth client_secret_post authentication")

	resp, err := httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("OAuth request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return "", fmt.Errorf("OAuth authentication failed with status %d: %s", resp.StatusCode, string(body))
	}

	return decodeToken(resp, logConfig, "client_secret_post")
}

// decodeToken decodes the token endpoint response and returns the access token.
// Returns an error if the response body cannot be parsed or the token is absent.
func decodeToken(resp *http.Response, logConfig logging.LoggerConfig, method string) (string, error) {
	var oauthResp oAuthResp
	if err := json.NewDecoder(resp.Body).Decode(&oauthResp); err != nil {
		return "", fmt.Errorf("failed to decode OAuth response: %w", err)
	}
	if oauthResp.AccessToken == "" {
		return "", fmt.Errorf("OAuth response did not include an access token")
	}
	logConfig.Logger.Info(logConfig.Ctx, "successfully authenticated with OAuth "+method)
	return oauthResp.AccessToken, nil
}
