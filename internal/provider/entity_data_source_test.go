// Copyright (c) IBM Corporation
// SPDX-License-Identifier: Apache-2.0

package provider

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

const (
	entityTestDataDir = "entity_data_source"

	entityVMFile            = "entity_vm.json"
	entityPodFile           = "entity_pod.json"
	entitySearchSingleFile  = "entity_vm_search_single.json"
	entitySearchNoAspects   = "entity_vm_search_no_aspects.json"
	entitySearchMultiple    = "entity_search_multiple.json"
	entitySearchDuplicates  = "entity_search_duplicates.json"
	entityDataSourceRef     = "data.turbonomic_entity.test"
	entityTestUUID          = "75923190000001"
	entityTestDisplayName   = "payment-service-prod-01"
	entityNotFoundBody      = `{"message":"entity not found"}`
	entityForbiddenBody     = `{"message":"access denied"}`
	entityEmptySearchResult = `[]`
)

func entityTestProviderConfig(mockServerURL string) string {
	return fmt.Sprintf(config, strings.TrimPrefix(mockServerURL, "https://"))
}

// entityRequest is one request received by the mock server.
type entityRequest struct {
	Method string
	Path   string
	Query  url.Values
}

// entityRequestLog records every request the mock server receives, so tests
// can assert on what the provider sent and not only on what it did with the
// response.
type entityRequestLog struct {
	mu   sync.Mutex
	reqs []entityRequest
}

func (l *entityRequestLog) add(r *http.Request) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.reqs = append(l.reqs, entityRequest{Method: r.Method, Path: r.URL.Path, Query: r.URL.Query()})
}

// get returns the GET requests whose path matches pattern, in arrival order.
// A {name} segment in the pattern matches any single path segment.
func (l *entityRequestLog) get(pattern string) []entityRequest {
	l.mu.Lock()
	defer l.mu.Unlock()
	var out []entityRequest
	for _, r := range l.reqs {
		if r.Method == http.MethodGet && matchPath(pattern, r.Path) {
			out = append(out, r)
		}
	}
	return out
}

// newEntityServer starts a TLS mock server that records every request. GET
// /api/v3/search is answered by search when it is not nil; every other request
// is answered from routes, then the login and tag routes.
func newEntityServer(t *testing.T, search http.HandlerFunc, routes ...MockRoute) (*httptest.Server, *entityRequestLog) {
	t.Helper()
	log := &entityRequestLog{}
	all := append(append([]MockRoute{}, routes...), LoginAndTagRoutes(t)...)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		log.add(r)
		if search != nil && r.Method == http.MethodGet && r.URL.Path == "/api/v3/search" {
			search(w, r)
			return
		}
		for _, route := range all {
			if r.Method == route.Method && matchPath(route.Path, r.URL.Path) {
				w.WriteHeader(route.ResponseCode)
				_, _ = fmt.Fprint(w, route.ResponseBody)
				return
			}
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(server.Close)
	return server, log
}

// entityRecordingServer is newEntityServer returning the provider configuration.
func entityRecordingServer(t *testing.T, search http.HandlerFunc, routes ...MockRoute) (string, *entityRequestLog) {
	t.Helper()
	server, log := newEntityServer(t, search, routes...)
	return entityTestProviderConfig(server.URL), log
}

func entityTestServer(t *testing.T, routes ...MockRoute) string {
	t.Helper()
	providerConfig, _ := entityRecordingServer(t, nil, routes...)
	return providerConfig
}

// requireEntityRequests fails the test when no request was recorded.
func requireEntityRequests(t *testing.T, reqs []entityRequest, what string) {
	t.Helper()
	if len(reqs) == 0 {
		t.Fatalf("expected at least one %s request, got none", what)
	}
}

// assertEntityParam checks the query parameter key on every request. An empty
// want means the parameter must be absent.
func assertEntityParam(t *testing.T, reqs []entityRequest, key, want string) {
	t.Helper()
	for _, r := range reqs {
		if want == "" {
			if r.Query.Has(key) {
				t.Errorf("%s %s: parameter %q = %q, want it absent", r.Method, r.Path, key, r.Query.Get(key))
			}
			continue
		}
		if got := r.Query.Get(key); got != want {
			t.Errorf("%s %s: parameter %q = %q, want %q", r.Method, r.Path, key, got, want)
		}
	}
}

func entitySearchRoute(body string) MockRoute {
	return MockRoute{Method: http.MethodGet, Path: "/api/v3/search", ResponseBody: body, ResponseCode: http.StatusOK}
}

func entityGetRoute(path, body string, code int) MockRoute {
	return MockRoute{Method: http.MethodGet, Path: path, ResponseBody: body, ResponseCode: code}
}

// Lookup by UUID populates every exported attribute.
func TestEntityDataSource_ByUUID(t *testing.T) {
	providerConfig, requests := entityRecordingServer(t, nil,
		entityGetRoute("/api/v3/entities/{id}", loadTestFile(t, entityTestDataDir, entityVMFile), http.StatusOK))

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{{
			Config: providerConfig + fmt.Sprintf(`
data "turbonomic_entity" "test" {
  uuid = %q
}
`, entityTestUUID),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(entityDataSourceRef, "id", entityTestUUID),
				resource.TestCheckResourceAttr(entityDataSourceRef, "uuid", entityTestUUID),
				resource.TestCheckResourceAttr(entityDataSourceRef, "display_name", entityTestDisplayName),
				resource.TestCheckResourceAttr(entityDataSourceRef, "class_name", "VirtualMachine"),
				resource.TestCheckResourceAttr(entityDataSourceRef, "state", "ACTIVE"),
				resource.TestCheckResourceAttr(entityDataSourceRef, "environment_type", "CLOUD"),
				resource.TestCheckResourceAttr(entityDataSourceRef, "discovered_by", "Dev"),
				resource.TestCheckResourceAttr(entityDataSourceRef, "tags.%", "2"),
				resource.TestCheckResourceAttr(entityDataSourceRef, "tags.env", "prod"),
				resource.TestCheckResourceAttr(entityDataSourceRef, "tags.team", "payments,platform"),
				resource.TestCheckResourceAttr(entityDataSourceRef, "cloud_details.provider", "AWS"),
				resource.TestCheckResourceAttr(entityDataSourceRef, "cloud_details.account_id", "75923180018400"),
				resource.TestCheckResourceAttr(entityDataSourceRef, "cloud_details.region", "aws-US East (Ohio)"),
				resource.TestCheckResourceAttr(entityDataSourceRef, "cloud_details.instance_type", "m5.large"),
			),
		}},
	})

	// The entity is read directly, with its aspects, and no search is made.
	gets := requests.get("/api/v3/entities/{id}")
	requireEntityRequests(t, gets, "GET /entities/{id}")
	for _, r := range gets {
		if r.Path != "/api/v3/entities/"+entityTestUUID {
			t.Errorf("entity request path = %q, want the configured uuid", r.Path)
		}
	}
	assertEntityParam(t, gets, "include_aspects", "true")
	if n := len(requests.get("/api/v3/search")); n != 0 {
		t.Errorf("lookup by uuid made %d search requests, want none", n)
	}
}

// Lookup by display name and class returns the exact match.
func TestEntityDataSource_ByDisplayNameAndClass(t *testing.T) {
	providerConfig, requests := entityRecordingServer(t, nil,
		entitySearchRoute(loadTestFile(t, entityTestDataDir, entitySearchSingleFile)))

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{{
			Config: providerConfig + fmt.Sprintf(`
data "turbonomic_entity" "test" {
  display_name = %q
  class_name   = "VirtualMachine"
}
`, entityTestDisplayName),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(entityDataSourceRef, "case_sensitive", "true"),
				resource.TestCheckResourceAttr(entityDataSourceRef, "id", entityTestUUID),
				resource.TestCheckResourceAttr(entityDataSourceRef, "uuid", entityTestUUID),
				resource.TestCheckResourceAttr(entityDataSourceRef, "display_name", entityTestDisplayName),
				resource.TestCheckResourceAttr(entityDataSourceRef, "class_name", "VirtualMachine"),
				resource.TestCheckResourceAttr(entityDataSourceRef, "tags.team", "payments,platform"),
				resource.TestCheckResourceAttr(entityDataSourceRef, "cloud_details.region", "aws-US East (Ohio)"),
			),
		}},
	})

	searches := requests.get("/api/v3/search")
	requireEntityRequests(t, searches, "GET /search")
	assertEntityParam(t, searches, "q", entityTestDisplayName)
	assertEntityParam(t, searches, "types", "VirtualMachine")
	assertEntityParam(t, searches, "cursor", "")
	// The search result already has its cloud aspect: no extra fetch.
	if n := len(requests.get("/api/v3/entities/{id}")); n != 0 {
		t.Errorf("made %d entity fetches, want none when the search result has aspects", n)
	}
}

// The search request carries the filters the user set and nothing else.
func TestEntityDataSource_SearchRequestParameters(t *testing.T) {
	tests := []struct {
		name      string
		config    string
		wantQ     string
		wantTypes string
	}{
		{
			name:      "display name and class",
			config:    `display_name = "payment-service-prod-01"` + "\n  " + `class_name = "VirtualMachine"`,
			wantQ:     "payment-service-prod-01",
			wantTypes: "VirtualMachine",
		},
		{
			name:      "class only",
			config:    `class_name = "VirtualMachine"`,
			wantTypes: "VirtualMachine",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			providerConfig, requests := entityRecordingServer(t, nil,
				entitySearchRoute(loadTestFile(t, entityTestDataDir, entitySearchSingleFile)))

			resource.Test(t, resource.TestCase{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Steps: []resource.TestStep{{
					Config: providerConfig + "\ndata \"turbonomic_entity\" \"test\" {\n  " + tc.config + "\n}\n",
					Check:  resource.TestCheckResourceAttr(entityDataSourceRef, "uuid", entityTestUUID),
				}},
			})

			searches := requests.get("/api/v3/search")
			requireEntityRequests(t, searches, "GET /search")
			assertEntityParam(t, searches, "q", tc.wantQ)
			assertEntityParam(t, searches, "types", tc.wantTypes)
			assertEntityParam(t, searches, "cursor", "")
		})
	}
}

// A cloud entity returned by search without its cloud aspect is fetched again by UUID.
func TestEntityDataSource_SearchHydratesCloudDetails(t *testing.T) {
	providerConfig, requests := entityRecordingServer(t, nil,
		entitySearchRoute(loadTestFile(t, entityTestDataDir, entitySearchNoAspects)),
		entityGetRoute("/api/v3/entities/{id}", loadTestFile(t, entityTestDataDir, entityVMFile), http.StatusOK))

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{{
			Config: providerConfig + fmt.Sprintf(`
data "turbonomic_entity" "test" {
  display_name = %q
  class_name   = "VirtualMachine"
}
`, entityTestDisplayName),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(entityDataSourceRef, "class_name", "VirtualMachine"),
				resource.TestCheckResourceAttr(entityDataSourceRef, "cloud_details.instance_type", "m5.large"),
				resource.TestCheckResourceAttr(entityDataSourceRef, "cloud_details.account_id", "75923180018400"),
			),
		}},
	})

	// The re-fetch asks for the hit's own uuid, with aspects.
	gets := requests.get("/api/v3/entities/{id}")
	requireEntityRequests(t, gets, "GET /entities/{id}")
	for _, r := range gets {
		if r.Path != "/api/v3/entities/"+entityTestUUID {
			t.Errorf("hydration request path = %q, want the search hit's uuid", r.Path)
		}
	}
	assertEntityParam(t, gets, "include_aspects", "true")
}

func TestEntityDataSource_CaseInsensitive(t *testing.T) {
	providerConfig := entityTestServer(t,
		entitySearchRoute(loadTestFile(t, entityTestDataDir, entitySearchSingleFile)))

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: providerConfig + `
data "turbonomic_entity" "test" {
  display_name = "PAYMENT-SERVICE-PROD-01"
  class_name   = "VirtualMachine"
}
`,
				// Case-sensitive by default: no match, so null.
				Check: resource.TestCheckNoResourceAttr(entityDataSourceRef, "uuid"),
			},
			{
				Config: providerConfig + `
data "turbonomic_entity" "test" {
  display_name   = "PAYMENT-SERVICE-PROD-01"
  class_name     = "VirtualMachine"
  case_sensitive = false
}
`,
				Check: resource.TestCheckResourceAttr(entityDataSourceRef, "uuid", entityTestUUID),
			},
		},
	})
}

// No match is not an error: the data source warns and returns null attributes.
func TestEntityDataSource_NotFound(t *testing.T) {
	providerConfig := entityTestServer(t,
		entitySearchRoute(entityEmptySearchResult),
		entityGetRoute("/api/v3/entities/{id}", entityNotFoundBody, http.StatusNotFound))

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: providerConfig + `
data "turbonomic_entity" "test" {
  display_name = "does-not-exist"
  class_name   = "VirtualMachine"
}
`,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(entityDataSourceRef, "display_name", "does-not-exist"),
					resource.TestCheckNoResourceAttr(entityDataSourceRef, "id"),
					resource.TestCheckNoResourceAttr(entityDataSourceRef, "uuid"),
					resource.TestCheckNoResourceAttr(entityDataSourceRef, "state"),
				),
			},
			{
				Config: providerConfig + `
data "turbonomic_entity" "test" {
  uuid = "0000"
}
`,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(entityDataSourceRef, "uuid", "0000"),
					resource.TestCheckNoResourceAttr(entityDataSourceRef, "id"),
					resource.TestCheckNoResourceAttr(entityDataSourceRef, "display_name"),
				),
			},
		},
	})
}

// A uuid that exists but belongs to another class is treated as not found.
func TestEntityDataSource_UUIDClassMismatch(t *testing.T) {
	providerConfig := entityTestServer(t,
		entityGetRoute("/api/v3/entities/{id}", loadTestFile(t, entityTestDataDir, entityVMFile), http.StatusOK))

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{{
			Config: providerConfig + fmt.Sprintf(`
data "turbonomic_entity" "test" {
  uuid       = %q
  class_name = "Storage"
}
`, entityTestUUID),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckNoResourceAttr(entityDataSourceRef, "id"),
				resource.TestCheckNoResourceAttr(entityDataSourceRef, "state"),
			),
		}},
	})
}

// Several matches are not an error: the data source warns and returns null
// attributes so nothing downstream can use the wrong entity.
func TestEntityDataSource_MultipleMatches(t *testing.T) {
	providerConfig := entityTestServer(t,
		entitySearchRoute(loadTestFile(t, entityTestDataDir, entitySearchMultiple)))

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: providerConfig + `
data "turbonomic_entity" "test" {
  display_name = "payment-service"
  class_name   = "ContainerPod"
}
`,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(entityDataSourceRef, "uuid", "75923190000002"),
					resource.TestCheckResourceAttr(entityDataSourceRef, "tags.app", "payment"),
					resource.TestCheckNoResourceAttr(entityDataSourceRef, "cloud_details.provider"),
				),
			},
			{
				// class_name alone is enough when it identifies one entity.
				Config: providerConfig + `
data "turbonomic_entity" "test" {
  class_name = "ContainerPod"
}
`,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(entityDataSourceRef, "uuid", "75923190000002"),
					resource.TestCheckResourceAttr(entityDataSourceRef, "display_name", "payment-service"),
				),
			},
			{
				// class_name alone matches two VMs: null again.
				Config: providerConfig + `
data "turbonomic_entity" "test" {
  class_name = "VirtualMachine"
}
`,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckNoResourceAttr(entityDataSourceRef, "uuid"),
					resource.TestCheckNoResourceAttr(entityDataSourceRef, "display_name"),
				),
			},
		},
	})
}

// display_name and class_name together can still be ambiguous (for example
// duplicate Google Cloud VM names); the user is then asked for a uuid.
func TestEntityDataSource_DuplicateNameAndClass(t *testing.T) {
	providerConfig := entityTestServer(t,
		entitySearchRoute(loadTestFile(t, entityTestDataDir, entitySearchDuplicates)))

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{{
			Config: providerConfig + `
data "turbonomic_entity" "test" {
  display_name = "vm-dup"
  class_name   = "VirtualMachine"
}
`,
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(entityDataSourceRef, "display_name", "vm-dup"),
				resource.TestCheckResourceAttr(entityDataSourceRef, "class_name", "VirtualMachine"),
				resource.TestCheckNoResourceAttr(entityDataSourceRef, "uuid"),
				resource.TestCheckNoResourceAttr(entityDataSourceRef, "state"),
			),
		}},
	})
}

func TestAmbiguousEntityDetail(t *testing.T) {
	m := []entityDTO{{UUID: "1", DisplayName: "a", ClassName: "VirtualMachine"}, {UUID: "2", DisplayName: "a", ClassName: "ContainerPod"}}
	tests := []struct {
		name, displayName, className, want string
	}{
		{"display_name only", "a", "", "set class_name as well"},
		{"class_name only", "", "VirtualMachine", "set display_name as well"},
		{"both", "a", "VirtualMachine", "set uuid to select"},
	}
	for _, tc := range tests {
		got := ambiguousEntityDetail(2, describeEntityCriteria("", tc.displayName, tc.className), tc.displayName, tc.className, m)
		if !strings.Contains(got, tc.want) {
			t.Errorf("%s: detail %q does not contain %q", tc.name, got, tc.want)
		}
		if !strings.Contains(got, "uuid 1") || !strings.Contains(got, "uuid 2") {
			t.Errorf("%s: detail %q does not list the matches", tc.name, got)
		}
	}
}

func TestEntityDataSource_PermissionDenied(t *testing.T) {
	providerConfig := entityTestServer(t,
		entityGetRoute("/api/v3/entities/{id}", entityForbiddenBody, http.StatusForbidden))

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{{
			Config: providerConfig + `
data "turbonomic_entity" "test" {
  uuid = "75923190000001"
}
`,
			ExpectError: regexp.MustCompile(`permission denied`),
		}},
	})
}

// A non-authorization API failure is a warning: the data source returns null.
func TestEntityDataSource_ServerErrorReturnsNull(t *testing.T) {
	failing := entityTestServer(t,
		MockRoute{Method: http.MethodGet, Path: "/api/v3/search", ResponseBody: `{"message":"internal error"}`, ResponseCode: http.StatusInternalServerError},
		entityGetRoute("/api/v3/entities/{id}", `{"message":"internal error"}`, http.StatusInternalServerError))

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: failing + `
data "turbonomic_entity" "test" {
  uuid = "75923190000001"
}
`,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(entityDataSourceRef, "uuid", "75923190000001"),
					resource.TestCheckNoResourceAttr(entityDataSourceRef, "id"),
					resource.TestCheckNoResourceAttr(entityDataSourceRef, "state"),
				),
			},
			{
				Config: failing + `
data "turbonomic_entity" "test" {
  display_name = "payment-service-prod-01"
  class_name   = "VirtualMachine"
}
`,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckNoResourceAttr(entityDataSourceRef, "id"),
					resource.TestCheckNoResourceAttr(entityDataSourceRef, "uuid"),
				),
			},
		},
	})
}

// If re-fetching a search hit by uuid fails, the search result is kept.
func TestEntityDataSource_HydrationFailureKeepsSearchResult(t *testing.T) {
	providerConfig := entityTestServer(t,
		entitySearchRoute(loadTestFile(t, entityTestDataDir, entitySearchNoAspects)),
		entityGetRoute("/api/v3/entities/{id}", `{"message":"internal error"}`, http.StatusInternalServerError))

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{{
			Config: providerConfig + fmt.Sprintf(`
data "turbonomic_entity" "test" {
  display_name = %q
  class_name   = "VirtualMachine"
}
`, entityTestDisplayName),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(entityDataSourceRef, "uuid", entityTestUUID),
				resource.TestCheckResourceAttr(entityDataSourceRef, "class_name", "VirtualMachine"),
				resource.TestCheckNoResourceAttr(entityDataSourceRef, "cloud_details.instance_type"),
			),
		}},
	})
}

func TestEntityDataSource_Validation(t *testing.T) {
	providerConfig := entityTestServer(t)

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: providerConfig + `
data "turbonomic_entity" "test" {
}
`,
				ExpectError: regexp.MustCompile(`(?s)At least one attribute out of`),
			},
			{
				// The search API needs an entity type, so display_name requires class_name.
				Config: providerConfig + `
data "turbonomic_entity" "test" {
  display_name = "x"
}
`,
				ExpectError: regexp.MustCompile(`(?s)Attribute .*class_name.* must be specified when`),
			},
		},
	})
}

func TestEntityCloudProvider(t *testing.T) {
	tests := map[string]string{
		"AWS":                "AWS",
		"AWS Billing":        "AWS",
		"Azure Subscription": "AZURE",
		"GCP Project":        "GCP",
		"Google Cloud":       "GCP",
		"vCenter":            "",
		"":                   "",
	}
	for in, want := range tests {
		if got := entityCloudProvider(in); got != want {
			t.Errorf("entityCloudProvider(%q) = %q, want %q", in, got, want)
		}
	}
}

// A 200 response that is not valid JSON is a warning and null attributes.
func TestEntityDataSource_MalformedResponseReturnsNull(t *testing.T) {
	providerConfig := entityTestServer(t,
		entityGetRoute("/api/v3/entities/{id}", `not json`, http.StatusOK),
		entitySearchRoute(`not json`))

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: providerConfig + `
data "turbonomic_entity" "test" {
  uuid = "75923190000001"
}
`,
				Check: resource.TestCheckNoResourceAttr(entityDataSourceRef, "id"),
			},
			{
				Config: providerConfig + `
data "turbonomic_entity" "test" {
  display_name = "payment-service-prod-01"
  class_name   = "VirtualMachine"
}
`,
				Check: resource.TestCheckNoResourceAttr(entityDataSourceRef, "uuid"),
			},
		},
	})
}

// A 403 while re-fetching a search hit is not hidden: the read fails.
func TestEntityDataSource_HydrationPermissionDenied(t *testing.T) {
	providerConfig := entityTestServer(t,
		entitySearchRoute(loadTestFile(t, entityTestDataDir, entitySearchNoAspects)),
		entityGetRoute("/api/v3/entities/{id}", entityForbiddenBody, http.StatusForbidden))

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{{
			Config: providerConfig + fmt.Sprintf(`
data "turbonomic_entity" "test" {
  display_name = %q
  class_name   = "VirtualMachine"
}
`, entityTestDisplayName),
			ExpectError: regexp.MustCompile(`permission denied`),
		}},
	})
}

// Duplicates that arrive on different pages are still detected.
func TestEntityDataSource_DuplicatesAcrossPages(t *testing.T) {
	providerConfig := entityPagedSearchServer(t,
		map[string]string{
			"":   entityPageBody("1", "vm-dup"),
			"c2": entityPageBody("2", "vm-dup"),
		},
		map[string]string{"": "c2"})

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{{
			Config: providerConfig + `
data "turbonomic_entity" "test" {
  display_name = "vm-dup"
  class_name   = "VirtualMachine"
}
`,
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(entityDataSourceRef, "display_name", "vm-dup"),
				resource.TestCheckNoResourceAttr(entityDataSourceRef, "uuid"),
				resource.TestCheckNoResourceAttr(entityDataSourceRef, "id"),
			),
		}},
	})
}

// uuid together with a matching class_name resolves the entity, and
// case_sensitive = false is accepted with a uuid lookup.
func TestEntityDataSource_UUIDWithClassName(t *testing.T) {
	providerConfig := entityTestServer(t,
		entityGetRoute("/api/v3/entities/{id}", loadTestFile(t, entityTestDataDir, entityVMFile), http.StatusOK))

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: providerConfig + fmt.Sprintf(`
data "turbonomic_entity" "test" {
  uuid       = %q
  class_name = "VirtualMachine"
}
`, entityTestUUID),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(entityDataSourceRef, "id", entityTestUUID),
					resource.TestCheckResourceAttr(entityDataSourceRef, "class_name", "VirtualMachine"),
					resource.TestCheckResourceAttr(entityDataSourceRef, "display_name", entityTestDisplayName),
				),
			},
			{
				Config: providerConfig + fmt.Sprintf(`
data "turbonomic_entity" "test" {
  uuid           = %q
  case_sensitive = false
}
`, entityTestUUID),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(entityDataSourceRef, "case_sensitive", "false"),
					resource.TestCheckResourceAttr(entityDataSourceRef, "id", entityTestUUID),
				),
			},
		},
	})
}

// uuid is not exclusive with the other filters: when uuid, display_name and
// class_name agree the entity is found, and when any of them disagrees it is
// reported as not found.
func TestEntityDataSource_UUIDWithDisplayNameAndClassName(t *testing.T) {
	providerConfig := entityTestServer(t,
		entityGetRoute("/api/v3/entities/{id}", loadTestFile(t, entityTestDataDir, entityVMFile), http.StatusOK))

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: providerConfig + fmt.Sprintf(`
data "turbonomic_entity" "test" {
  uuid         = %q
  display_name = %q
  class_name   = "VirtualMachine"
}
`, entityTestUUID, entityTestDisplayName),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(entityDataSourceRef, "id", entityTestUUID),
					resource.TestCheckResourceAttr(entityDataSourceRef, "uuid", entityTestUUID),
					resource.TestCheckResourceAttr(entityDataSourceRef, "display_name", entityTestDisplayName),
					resource.TestCheckResourceAttr(entityDataSourceRef, "class_name", "VirtualMachine"),
				),
			},
			{
				Config: providerConfig + fmt.Sprintf(`
data "turbonomic_entity" "test" {
  uuid           = %q
  display_name   = %q
  class_name     = "VirtualMachine"
  case_sensitive = false
}
`, entityTestUUID, strings.ToUpper(entityTestDisplayName)),
				Check: resource.TestCheckResourceAttr(entityDataSourceRef, "id", entityTestUUID),
			},
			{
				Config: providerConfig + fmt.Sprintf(`
data "turbonomic_entity" "test" {
  uuid         = %q
  display_name = "some-other-name"
  class_name   = "VirtualMachine"
}
`, entityTestUUID),
				Check: resource.TestCheckNoResourceAttr(entityDataSourceRef, "id"),
			},
		},
	})
}

// A non-cloud entity read by uuid has no cloud details.
func TestEntityDataSource_NonCloudEntityByUUID(t *testing.T) {
	providerConfig := entityTestServer(t,
		entityGetRoute("/api/v3/entities/{id}", loadTestFile(t, entityTestDataDir, entityPodFile), http.StatusOK))

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{{
			Config: providerConfig + `
data "turbonomic_entity" "test" {
  uuid = "75923190000002"
}
`,
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(entityDataSourceRef, "id", "75923190000002"),
				resource.TestCheckResourceAttr(entityDataSourceRef, "class_name", "ContainerPod"),
				resource.TestCheckResourceAttr(entityDataSourceRef, "environment_type", "ONPREM"),
				resource.TestCheckResourceAttr(entityDataSourceRef, "tags.app", "payment"),
				resource.TestCheckNoResourceAttr(entityDataSourceRef, "cloud_details.provider"),
				resource.TestCheckNoResourceAttr(entityDataSourceRef, "cloud_details.region"),
			),
		}},
	})
}

// If re-fetching a search hit returns a different entity, it is not swapped in:
// the search result is kept.
func TestEntityDataSource_HydrationReturnsDifferentEntity(t *testing.T) {
	providerConfig := entityTestServer(t,
		entitySearchRoute(loadTestFile(t, entityTestDataDir, entitySearchNoAspects)),
		entityGetRoute("/api/v3/entities/{id}", loadTestFile(t, entityTestDataDir, entityPodFile), http.StatusOK))

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{{
			Config: providerConfig + fmt.Sprintf(`
data "turbonomic_entity" "test" {
  display_name = %q
  class_name   = "VirtualMachine"
}
`, entityTestDisplayName),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(entityDataSourceRef, "uuid", entityTestUUID),
				resource.TestCheckResourceAttr(entityDataSourceRef, "class_name", "VirtualMachine"),
				resource.TestCheckResourceAttr(entityDataSourceRef, "display_name", entityTestDisplayName),
				resource.TestCheckResourceAttr(entityDataSourceRef, "cloud_details.provider", "AWS"),
				resource.TestCheckNoResourceAttr(entityDataSourceRef, "tags.app"),
			),
		}},
	})
}

// A single match on a later page is found, and the cursor is passed through.
func TestEntityDataSource_SingleMatchAcrossPages(t *testing.T) {
	providerConfig, requests := entityPagedSearchServerWithLog(t,
		map[string]string{
			"":   entityPageBody("1", "vm-target-extra"),
			"c2": entityPageBody("2", "vm-target"),
		},
		map[string]string{"": "c2"})

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{{
			Config: providerConfig + `
data "turbonomic_entity" "test" {
  display_name = "vm-target"
  class_name   = "VirtualMachine"
}
`,
			Check: resource.TestCheckResourceAttr(entityDataSourceRef, "uuid", "2"),
		}},
	})

	cursors := entitySearchCursors(requests.get("/api/v3/search"))
	if cursors[""] == 0 || cursors["c2"] == 0 || len(cursors) != 2 {
		t.Errorf("search cursors = %v, want only the first page and c2", cursors)
	}
}

// A cursor cycle must not loop forever. The three distinct entities make the
// lookup ambiguous, so the result is null.
func TestEntityDataSource_CursorCycleStops(t *testing.T) {
	providerConfig, requests := entityPagedSearchServerWithLog(t,
		map[string]string{
			"":   entityPageBody("1", "vm-a"),
			"c2": entityPageBody("2", "vm-b"),
			"c3": entityPageBody("3", "vm-c"),
		},
		map[string]string{"": "c2", "c2": "c3", "c3": "c2"})

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{{
			Config: providerConfig + `
data "turbonomic_entity" "test" {
  class_name = "VirtualMachine"
}
`,
			Check: resource.TestCheckNoResourceAttr(entityDataSourceRef, "uuid"),
		}},
	})

	// Every read makes exactly one pass over the three pages.
	cursors := entitySearchCursors(requests.get("/api/v3/search"))
	if len(cursors) != 3 || cursors[""] == 0 || cursors[""] != cursors["c2"] || cursors[""] != cursors["c3"] {
		t.Errorf("search cursors = %v, want one request per page for each read", cursors)
	}
}

func TestEntityDataSource_EmptyStringValidation(t *testing.T) {
	providerConfig := entityTestServer(t)
	tooShort := regexp.MustCompile(`(?s)string\s+length\s+must\s+be\s+at\s+least\s+1`)

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: providerConfig + `
data "turbonomic_entity" "test" {
  uuid = ""
}
`,
				ExpectError: tooShort,
			},
			{
				Config: providerConfig + `
data "turbonomic_entity" "test" {
  display_name = ""
  class_name   = "VirtualMachine"
}
`,
				ExpectError: tooShort,
			},
			{
				Config: providerConfig + `
data "turbonomic_entity" "test" {
  display_name = "vm"
  class_name   = ""
}
`,
				ExpectError: tooShort,
			},
		},
	})
}
