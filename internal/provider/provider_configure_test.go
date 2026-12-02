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

package provider

import (
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

// oauthTokenResp is a valid OAuth token response accepted by the v2 client.
const oauthTokenResp = `{"access_token":"test-access-token","token_type":"Bearer","expires_in":3600,"scope":"role:OBSERVER"}`

// oauthPostOnlyHandler emulates a token endpoint that only supports
// client_secret_post: requests using client_secret_basic get HTTP 401, which
// makes both the v1 and v2 clients fall back to client_secret_post.
func oauthPostOnlyHandler(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.Header.Get("Authorization"), "Basic ") {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	if err := r.ParseForm(); err != nil ||
		r.PostForm.Get("client_id") != "test-client" ||
		r.PostForm.Get("client_secret") != "test-secret" {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	w.WriteHeader(http.StatusOK)
	_, _ = fmt.Fprint(w, oauthTokenResp)
}

// oauthRoutes returns the mock routes required for a complete OAuth provider
// authentication flow (both client_secret_basic on /oauth2/token and the v2
// login path reusing the same endpoint).
func oauthRoutes(statusCode int, body string) []MockRoute {
	return []MockRoute{
		{
			Method:       http.MethodPost,
			Path:         "/oauth2/token",
			ResponseCode: statusCode,
			ResponseBody: body,
		},
	}
}

// ---------------------------------------------------------------------------
// StringsWithValues unit tests — no network required
// ---------------------------------------------------------------------------

func TestStringsWithValues_AllEmpty(t *testing.T) {
	result := StringsWithValues("", "", "")
	if len(result) != 0 {
		t.Errorf("expected empty slice, got %v", result)
	}
}

func TestStringsWithValues_AllSet(t *testing.T) {
	result := StringsWithValues("a", "b", "c")
	if len(result) != 3 {
		t.Errorf("expected 3 elements, got %d", len(result))
	}
}

func TestStringsWithValues_Mixed(t *testing.T) {
	result := StringsWithValues("a", "", "c")
	if len(result) != 2 {
		t.Errorf("expected 2 elements, got %d: %v", len(result), result)
	}
}

func TestStringsWithValues_None(t *testing.T) {
	result := StringsWithValues()
	if len(result) != 0 {
		t.Errorf("expected empty slice for no args, got %v", result)
	}
}

// ---------------------------------------------------------------------------
// Provider Configure — validation errors (no network required)
// ---------------------------------------------------------------------------

func TestProvider_MissingHostname(t *testing.T) {
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: `provider "turbonomic" {
					username   = "testuser"
					password   = "password"
					skipverify = true
				}
` + resourceConfig,
				ExpectError: regexp.MustCompile(`missing turbonomic api hostname`),
			},
		},
	})
}

// TestProvider_OAuthTakesPrecedenceOverUsername verifies that when both
// username/password and OAuth credentials are configured, OAuth is used. The
// /login endpoint fails, so the test only passes if it is never called.
func TestProvider_OAuthTakesPrecedenceOverUsername(t *testing.T) {
	mockServer := mockTurboServer(t, append(append([]MockRoute{
		{
			Method:       http.MethodPost,
			Path:         "/api/v3/login",
			ResponseCode: http.StatusInternalServerError,
			ResponseBody: `{"status":"login must not be used"}`,
		},
	}, oauthRoutes(http.StatusOK, oauthTokenResp)...), append([]MockRoute{
		{
			Method:       http.MethodPost,
			Path:         "/api/v3/search",
			ResponseBody: loadTestFile(t, cloudTestDataBaseDir, searchRespTestData),
			ResponseCode: http.StatusOK,
		},
		{
			Method:       http.MethodPost,
			Path:         "/api/v3/entities/{id}/actions",
			ResponseBody: loadTestFile(t, cloudTestDataBaseDir, validVmActionRespTestData),
			ResponseCode: http.StatusOK,
		},
	}, LoginAndTagRoutes(t)...)...))
	defer mockServer.Close()

	host := strings.TrimPrefix(mockServer.URL, "https://")
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: fmt.Sprintf(`provider "turbonomic" {
					hostname      = %q
					username      = "testuser"
					password      = "password"
					client_id     = "test-client"
					client_secret = "test-secret"
					role          = "OBSERVER"
					skipverify    = true
				}
`, host) + resourceConfig,
			},
		},
	})
}

// passwordAuthRoutes returns the mock routes needed for a successful
// username/password provider configuration. The OAuth token endpoint is not
// served, so any attempt to use OAuth fails.
func passwordAuthRoutes(t *testing.T) []MockRoute {
	return append([]MockRoute{
		{
			Method:       http.MethodPost,
			Path:         "/api/v3/search",
			ResponseBody: loadTestFile(t, cloudTestDataBaseDir, searchRespTestData),
			ResponseCode: http.StatusOK,
		},
		{
			Method:       http.MethodPost,
			Path:         "/api/v3/entities/{id}/actions",
			ResponseBody: loadTestFile(t, cloudTestDataBaseDir, validVmActionRespTestData),
			ResponseCode: http.StatusOK,
		},
	}, LoginAndTagRoutes(t)...)
}

// TestProvider_PartialOAuthFallsBackToUsernamePassword verifies that OAuth is
// only selected when client_id, client_secret and role are all set; with a
// partial OAuth set the provider uses username/password.
func TestProvider_PartialOAuthFallsBackToUsernamePassword(t *testing.T) {
	cases := map[string]string{
		"client_id_only":         `client_id = "cid"`,
		"client_secret_only":     `client_secret = "secret"`,
		"role_only":              `role = "ADMINISTRATOR"`,
		"client_id_and_secret":   "client_id = \"cid\"\nclient_secret = \"secret\"",
		"client_id_and_role":     "client_id = \"cid\"\nrole = \"ADMINISTRATOR\"",
		"client_secret_and_role": "client_secret = \"secret\"\nrole = \"ADMINISTRATOR\"",
		"invalid_role_only":      `role = "SUPERADMIN"`,
	}

	for name, partial := range cases {
		partial := partial
		t.Run(name, func(t *testing.T) {
			mockServer := mockTurboServer(t, passwordAuthRoutes(t))
			defer mockServer.Close()

			host := strings.TrimPrefix(mockServer.URL, "https://")
			resource.Test(t, resource.TestCase{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Steps: []resource.TestStep{
					{
						Config: fmt.Sprintf(`provider "turbonomic" {
					hostname   = %q
					username   = "administrator"
					password   = "administrator"
					skipverify = true
					%s
				}
`, host, partial) + resourceConfig,
					},
				},
			})
		})
	}
}

func TestProvider_ClientSecretWithoutClientID(t *testing.T) {
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: `provider "turbonomic" {
					hostname      = "localhost"
					client_secret = "secret"
					role          = "OBSERVER"
					skipverify    = true
				}
` + resourceConfig,
				ExpectError: regexp.MustCompile(`missing turbonomic api credentials`),
			},
		},
	})
}

func TestProvider_NoCredentials(t *testing.T) {
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: `provider "turbonomic" {
					hostname   = "localhost"
					skipverify = true
				}
` + resourceConfig,
				ExpectError: regexp.MustCompile(`missing turbonomic api credentials`),
			},
		},
	})
}

func TestProvider_UsernameWithoutPassword(t *testing.T) {
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: `provider "turbonomic" {
					hostname   = "localhost"
					username   = "testuser"
					skipverify = true
				}
` + resourceConfig,
				ExpectError: regexp.MustCompile(`invalid attribute combination -> username/password`),
			},
		},
	})
}

func TestProvider_ClientIDWithoutSecret(t *testing.T) {
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: `provider "turbonomic" {
					hostname   = "localhost"
					client_id  = "cid"
					skipverify = true
				}
` + resourceConfig,
				ExpectError: regexp.MustCompile(`missing turbonomic api credentials`),
			},
		},
	})
}

func TestProvider_ClientIDWithoutRole(t *testing.T) {
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: `provider "turbonomic" {
					hostname      = "localhost"
					client_id     = "cid"
					client_secret = "secret"
					skipverify    = true
				}
` + resourceConfig,
				ExpectError: regexp.MustCompile(`missing turbonomic api credentials`),
			},
		},
	})
}

func TestProvider_InvalidRole(t *testing.T) {
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: `provider "turbonomic" {
					hostname      = "localhost"
					client_id     = "cid"
					client_secret = "secret"
					role          = "SUPERADMIN"
					skipverify    = true
				}
` + resourceConfig,
				ExpectError: regexp.MustCompile(`invalid attribute value match -> unknown role`),
			},
		},
	})
}

// TestProvider_RoleNotInRoleApiDTOName verifies that the role is matched
// case-sensitively against the Turbonomic role names, so a lowercase role is
// rejected.
func TestProvider_RoleNotInRoleApiDTOName(t *testing.T) {
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: `provider "turbonomic" {
					hostname      = "localhost"
					client_id     = "cid"
					client_secret = "secret"
					role          = "observer"
					skipverify    = true
				}
` + resourceConfig,
				ExpectError: regexp.MustCompile(`invalid attribute value match -> unknown role`),
			},
		},
	})
}

// ---------------------------------------------------------------------------
// Provider Configure — all valid roles are accepted
// ---------------------------------------------------------------------------

func TestProvider_AllValidRolesAccepted(t *testing.T) {
	roles := []string{
		"ADMINISTRATOR", "SITE_ADMIN", "AUTOMATOR", "DEPLOYER",
		"ADVISOR", "OBSERVER", "OPERATIONAL_OBSERVER",
		"SHARED_ADVISOR", "SHARED_OBSERVER", "REPORT_EDITOR",
	}

	for _, role := range roles {
		role := role
		t.Run(role, func(t *testing.T) {
			// The role validation runs before any network call, so we can use
			// an unreachable hostname and check for a network error, not a
			// role-validation error.
			resource.Test(t, resource.TestCase{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Steps: []resource.TestStep{
					{
						Config: fmt.Sprintf(`provider "turbonomic" {
							hostname      = "localhost"
							client_id     = "cid"
							client_secret = "secret"
							role          = %q
							skipverify    = true
						}
`, role) + resourceConfig,
						// Role passed validation; failure is a connection error.
						ExpectError: regexp.MustCompile(`(?i)(unable to create|connection refused|no such host)`),
					},
				},
			})
		})
	}
}

// ---------------------------------------------------------------------------
// Provider Configure — successful authentication paths
// ---------------------------------------------------------------------------

func TestProvider_OAuthClientSecretBasic(t *testing.T) {
	mockServer := mockTurboServer(t, append(
		append(
			oauthRoutes(http.StatusOK, oauthTokenResp),
			[]MockRoute{
				{
					Method:       http.MethodPost,
					Path:         "/api/v3/search",
					ResponseBody: loadTestFile(t, cloudTestDataBaseDir, searchRespTestData),
					ResponseCode: http.StatusOK,
				},
				{
					Method:       http.MethodPost,
					Path:         "/api/v3/entities/{id}/actions",
					ResponseBody: loadTestFile(t, cloudTestDataBaseDir, validVmActionRespTestData),
					ResponseCode: http.StatusOK,
				},
			}...,
		),
		LoginAndTagRoutes(t)...,
	))
	defer mockServer.Close()

	host := strings.TrimPrefix(mockServer.URL, "https://")
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: fmt.Sprintf(`provider "turbonomic" {
					hostname      = %q
					client_id     = "test-client"
					client_secret = "test-secret"
					role          = "OBSERVER"
					skipverify    = true
				}
`, host) + resourceConfig,
			},
		},
	})
}

// bearerRolesHandler serves /roles only when the request carries the bearer
// token issued by the OAuth token endpoint, proving that the v2 client
// authenticated with OAuth.
func bearerRolesHandler(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") != "Bearer test-access-token" {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	w.WriteHeader(http.StatusOK)
	_, _ = fmt.Fprint(w, `[{"uuid":"1","name":"OBSERVER","displayName":"Observer","description":"read only"}]`)
}

// TestProvider_OAuthClientSecretPost_Fallback verifies that the provider
// succeeds when the token endpoint only accepts client_secret_post (i.e. the
// basic method returns 401) for both the v1 and v2 clients, and that the v2
// client sends the issued bearer token on its API requests.
func TestProvider_OAuthClientSecretPost_Fallback(t *testing.T) {
	mockServer := mockTurboServer(t, append(
		append(
			[]MockRoute{
				{
					Method:       http.MethodPost,
					Path:         "/oauth2/token",
					ResponseFunc: oauthPostOnlyHandler,
				},
				{
					Method:       http.MethodGet,
					Path:         "/api/v3/roles",
					ResponseFunc: bearerRolesHandler,
				},
			},
			[]MockRoute{
				{
					Method:       http.MethodPost,
					Path:         "/api/v3/search",
					ResponseBody: loadTestFile(t, cloudTestDataBaseDir, searchRespTestData),
					ResponseCode: http.StatusOK,
				},
				{
					Method:       http.MethodPost,
					Path:         "/api/v3/entities/{id}/actions",
					ResponseBody: loadTestFile(t, cloudTestDataBaseDir, validVmActionRespTestData),
					ResponseCode: http.StatusOK,
				},
			}...,
		),
		LoginAndTagRoutes(t)...,
	))
	defer mockServer.Close()

	host := strings.TrimPrefix(mockServer.URL, "https://")
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: fmt.Sprintf(`provider "turbonomic" {
					hostname      = %q
					client_id     = "test-client"
					client_secret = "test-secret"
					role          = "OBSERVER"
					skipverify    = true
				}
				data "turbonomic_role" "observer" {
					name = "OBSERVER"
				}
`, host) + resourceConfig,
			},
		},
	})
}

// TestProvider_V2ClientFailure verifies that when the v2 client cannot
// authenticate (the token response carries no access_token, which the v1 client
// tolerates but the v2 client rejects), the provider still configures with a
// warning and v2-backed data sources report that the v2 client is unavailable.
func TestProvider_V2ClientFailure(t *testing.T) {
	mockServer := mockTurboServer(t, append(
		oauthRoutes(http.StatusOK, `{"status":"ok"}`),
		LoginAndTagRoutes(t)...,
	))
	defer mockServer.Close()

	host := strings.TrimPrefix(mockServer.URL, "https://")
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: fmt.Sprintf(`provider "turbonomic" {
					hostname      = %q
					client_id     = "test-client"
					client_secret = "test-secret"
					role          = "OBSERVER"
					skipverify    = true
				}
				data "turbonomic_role" "observer" {}
`, host),
				ExpectError: regexp.MustCompile(`v2 client not available`),
			},
		},
	})
}

func TestProvider_UsernamePassword_Success(t *testing.T) {
	mockServer := mockTurboServer(t, append([]MockRoute{
		{
			Method:       http.MethodPost,
			Path:         "/api/v3/search",
			ResponseBody: loadTestFile(t, cloudTestDataBaseDir, searchRespTestData),
			ResponseCode: http.StatusOK,
		},
		{
			Method:       http.MethodPost,
			Path:         "/api/v3/entities/{id}/actions",
			ResponseBody: loadTestFile(t, cloudTestDataBaseDir, validVmActionRespTestData),
			ResponseCode: http.StatusOK,
		},
	}, LoginAndTagRoutes(t)...))
	defer mockServer.Close()

	host := strings.TrimPrefix(mockServer.URL, "https://")
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: fmt.Sprintf(`provider "turbonomic" {
					hostname   = %q
					username   = "testuser"
					password   = "password"
					skipverify = true
				}
`, host) + resourceConfig,
			},
		},
	})
}

// ---------------------------------------------------------------------------
// Provider Configure — environment variable fallback
// ---------------------------------------------------------------------------

func TestProvider_EnvVarFallback_Username(t *testing.T) {
	mockServer := mockTurboServer(t, append([]MockRoute{
		{
			Method:       http.MethodPost,
			Path:         "/api/v3/search",
			ResponseBody: loadTestFile(t, cloudTestDataBaseDir, searchRespTestData),
			ResponseCode: http.StatusOK,
		},
		{
			Method:       http.MethodPost,
			Path:         "/api/v3/entities/{id}/actions",
			ResponseBody: loadTestFile(t, cloudTestDataBaseDir, validVmActionRespTestData),
			ResponseCode: http.StatusOK,
		},
	}, LoginAndTagRoutes(t)...))
	defer mockServer.Close()

	host := strings.TrimPrefix(mockServer.URL, "https://")
	t.Setenv("TURBO_HOSTNAME", host)
	t.Setenv("TURBO_USERNAME", "testuser")
	t.Setenv("TURBO_PASSWORD", "password")

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				// No credentials in the HCL — all come from env vars.
				Config: `provider "turbonomic" { skipverify = true }
` + resourceConfig,
			},
		},
	})
}

func TestProvider_EnvVarFallback_OAuth(t *testing.T) {
	mockServer := mockTurboServer(t, append(
		append(
			oauthRoutes(http.StatusOK, oauthTokenResp),
			[]MockRoute{
				{
					Method:       http.MethodPost,
					Path:         "/api/v3/search",
					ResponseBody: loadTestFile(t, cloudTestDataBaseDir, searchRespTestData),
					ResponseCode: http.StatusOK,
				},
				{
					Method:       http.MethodPost,
					Path:         "/api/v3/entities/{id}/actions",
					ResponseBody: loadTestFile(t, cloudTestDataBaseDir, validVmActionRespTestData),
					ResponseCode: http.StatusOK,
				},
			}...,
		),
		LoginAndTagRoutes(t)...,
	))
	defer mockServer.Close()

	host := strings.TrimPrefix(mockServer.URL, "https://")
	t.Setenv("TURBO_HOSTNAME", host)
	t.Setenv("TURBO_CLIENT_ID", "test-client")
	t.Setenv("TURBO_CLIENT_SECRET", "test-secret")
	t.Setenv("TURBO_ROLE", "OBSERVER")

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: `provider "turbonomic" { skipverify = true }
` + resourceConfig,
			},
		},
	})
}

// TestProvider_HCLOverridesEnvVar verifies that an explicit HCL value takes
// precedence over the corresponding environment variable.
func TestProvider_HCLOverridesEnvVar(t *testing.T) {
	// Point env var at an unreachable host.
	t.Setenv("TURBO_HOSTNAME", "env-var-host.invalid")

	mockServer := mockTurboServer(t, append([]MockRoute{
		{
			Method:       http.MethodPost,
			Path:         "/api/v3/search",
			ResponseBody: loadTestFile(t, cloudTestDataBaseDir, searchRespTestData),
			ResponseCode: http.StatusOK,
		},
		{
			Method:       http.MethodPost,
			Path:         "/api/v3/entities/{id}/actions",
			ResponseBody: loadTestFile(t, cloudTestDataBaseDir, validVmActionRespTestData),
			ResponseCode: http.StatusOK,
		},
	}, LoginAndTagRoutes(t)...))
	defer mockServer.Close()

	// HCL hostname points at the real mock server — it must win.
	host := strings.TrimPrefix(mockServer.URL, "https://")
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: fmt.Sprintf(`provider "turbonomic" {
					hostname   = %q
					username   = "testuser"
					password   = "password"
					skipverify = true
				}
`, host) + resourceConfig,
			},
		},
	})
}

// TestProvider_UnreachableHost verifies that an unreachable hostname produces
// a clear error referring to the Turbonomic API client creation failure.
func TestProvider_UnreachableHost(t *testing.T) {
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: `provider "turbonomic" {
					hostname   = "unreachable.invalid"
					username   = "testuser"
					password   = "password"
					skipverify = true
				}
` + resourceConfig,
				ExpectError: regexp.MustCompile(`unable to create turbonomic api client`),
			},
		},
	})
}
