// Copyright (c) IBM Corporation
// SPDX-License-Identifier: Apache-2.0

package provider

import (
	"fmt"
	"net/http"
	"regexp"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

const entitiesDataSourceRef = "data.turbonomic_entities.test"

func TestEntitiesDataSource_ByDisplayName(t *testing.T) {
	providerConfig := entityTestServer(t,
		entitySearchRoute(loadTestFile(t, entityTestDataDir, entitySearchMultiple)))

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{{
			Config: providerConfig + `
data "turbonomic_entities" "test" {
  display_name = "payment-service"
  class_name   = "ContainerPod"
}
`,
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(entitiesDataSourceRef, "case_sensitive", "true"),
				resource.TestCheckResourceAttr(entitiesDataSourceRef, "entities.#", "1"),
				resource.TestCheckResourceAttr(entitiesDataSourceRef, "entities.0.uuid", "75923190000002"),
				resource.TestCheckResourceAttr(entitiesDataSourceRef, "entities.0.class_name", "ContainerPod"),
				resource.TestCheckResourceAttr(entitiesDataSourceRef, "entities.0.tags.app", "payment"),
				resource.TestCheckResourceAttr(entitiesDataSourceRef, "entities.0.discovered_by", "k8s-1"),
			),
		}},
	})
}

func TestEntitiesDataSource_ByClassName(t *testing.T) {
	providerConfig := entityTestServer(t,
		entitySearchRoute(loadTestFile(t, entityTestDataDir, entitySearchMultiple)))

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{{
			Config: providerConfig + `
data "turbonomic_entities" "test" {
  class_name = "VirtualMachine"
}
`,
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(entitiesDataSourceRef, "entities.#", "2"),
				resource.TestCheckResourceAttr(entitiesDataSourceRef, "entities.0.display_name", "payment-service"),
				resource.TestCheckResourceAttr(entitiesDataSourceRef, "entities.1.display_name", "payment-service-extra"),
			),
		}},
	})
}

// Cloud details are included for each element, hydrating them when search omits the aspect.
func TestEntitiesDataSource_CloudDetails(t *testing.T) {
	providerConfig := entityTestServer(t,
		entitySearchRoute(loadTestFile(t, entityTestDataDir, entitySearchNoAspects)),
		entityGetRoute("/api/v3/entities/{id}", loadTestFile(t, entityTestDataDir, entityVMFile), http.StatusOK))

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{{
			Config: providerConfig + fmt.Sprintf(`
data "turbonomic_entities" "test" {
  display_name = %q
  class_name   = "VirtualMachine"
}
`, entityTestDisplayName),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(entitiesDataSourceRef, "entities.#", "1"),
				resource.TestCheckResourceAttr(entitiesDataSourceRef, "entities.0.cloud_details.provider", "AWS"),
				resource.TestCheckResourceAttr(entitiesDataSourceRef, "entities.0.cloud_details.region", "aws-US East (Ohio)"),
				resource.TestCheckResourceAttr(entitiesDataSourceRef, "entities.0.cloud_details.instance_type", "m5.large"),
				resource.TestCheckResourceAttr(entitiesDataSourceRef, "entities.0.tags.team", "payments,platform"),
			),
		}},
	})
}

// No match is an empty list, not an error.
func TestEntitiesDataSource_NoMatch(t *testing.T) {
	providerConfig := entityTestServer(t, entitySearchRoute(entityEmptySearchResult))

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{{
			Config: providerConfig + `
data "turbonomic_entities" "test" {
  display_name = "does-not-exist"
  class_name   = "VirtualMachine"
}
`,
			Check: resource.TestCheckResourceAttr(entitiesDataSourceRef, "entities.#", "0"),
		}},
	})
}

func TestEntitiesDataSource_CaseInsensitive(t *testing.T) {
	providerConfig := entityTestServer(t,
		entitySearchRoute(loadTestFile(t, entityTestDataDir, entitySearchSingleFile)))

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: providerConfig + `
data "turbonomic_entities" "test" {
  display_name = "PAYMENT-SERVICE-PROD-01"
  class_name   = "VirtualMachine"
}
`,
				Check: resource.TestCheckResourceAttr(entitiesDataSourceRef, "entities.#", "0"),
			},
			{
				Config: providerConfig + `
data "turbonomic_entities" "test" {
  display_name   = "PAYMENT-SERVICE-PROD-01"
  class_name     = "VirtualMachine"
  case_sensitive = false
}
`,
				Check: resource.TestCheckResourceAttr(entitiesDataSourceRef, "entities.#", "1"),
			},
		},
	})
}

func TestEntitiesDataSource_PermissionDenied(t *testing.T) {
	providerConfig := entityTestServer(t,
		MockRoute{Method: http.MethodGet, Path: "/api/v3/search", ResponseBody: entityForbiddenBody, ResponseCode: http.StatusForbidden})

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{{
			Config: providerConfig + `
data "turbonomic_entities" "test" {
  class_name = "VirtualMachine"
}
`,
			ExpectError: regexp.MustCompile(`permission denied`),
		}},
	})
}

// A non-authorization API failure gives an empty list and a warning.
func TestEntitiesDataSource_ServerErrorReturnsEmpty(t *testing.T) {
	providerConfig := entityTestServer(t,
		MockRoute{Method: http.MethodGet, Path: "/api/v3/search", ResponseBody: `{"message":"internal error"}`, ResponseCode: http.StatusInternalServerError})

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{{
			Config: providerConfig + `
data "turbonomic_entities" "test" {
  class_name = "VirtualMachine"
}
`,
			Check: resource.TestCheckResourceAttr(entitiesDataSourceRef, "entities.#", "0"),
		}},
	})
}

func TestEntitiesDataSource_RequiresClassName(t *testing.T) {
	providerConfig := entityTestServer(t)

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{{
			// The search API needs an entity type, so class_name is required.
			Config: providerConfig + `
data "turbonomic_entities" "test" {
  display_name = "payment-service"
}
`,
			ExpectError: regexp.MustCompile(`(?s)class_name.*is required`),
		}},
	})
}

// Entities that share a display name and class are all returned, so the
// user can choose between them.
func TestEntitiesDataSource_DuplicateNameAndClass(t *testing.T) {
	providerConfig := entityTestServer(t,
		entitySearchRoute(loadTestFile(t, entityTestDataDir, entitySearchDuplicates)))

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{{
			Config: providerConfig + `
data "turbonomic_entities" "test" {
  display_name = "vm-dup"
  class_name   = "VirtualMachine"
}
`,
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(entitiesDataSourceRef, "entities.#", "2"),
				resource.TestCheckResourceAttr(entitiesDataSourceRef, "entities.0.uuid", "88000000000001"),
				resource.TestCheckResourceAttr(entitiesDataSourceRef, "entities.0.discovered_by", "gcp-project-a"),
				resource.TestCheckResourceAttr(entitiesDataSourceRef, "entities.1.uuid", "88000000000002"),
				resource.TestCheckResourceAttr(entitiesDataSourceRef, "entities.1.discovered_by", "gcp-project-b"),
			),
		}},
	})
}

// If re-fetching a search hit fails, the search result is kept.
func TestEntitiesDataSource_HydrationFailureKeepsSearchResult(t *testing.T) {
	providerConfig := entityTestServer(t,
		entitySearchRoute(loadTestFile(t, entityTestDataDir, entitySearchNoAspects)),
		entityGetRoute("/api/v3/entities/{id}", `{"message":"internal error"}`, http.StatusInternalServerError))

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{{
			Config: providerConfig + fmt.Sprintf(`
data "turbonomic_entities" "test" {
  display_name = %q
  class_name   = "VirtualMachine"
}
`, entityTestDisplayName),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(entitiesDataSourceRef, "entities.#", "1"),
				resource.TestCheckResourceAttr(entitiesDataSourceRef, "entities.0.uuid", entityTestUUID),
				resource.TestCheckNoResourceAttr(entitiesDataSourceRef, "entities.0.cloud_details.instance_type"),
			),
		}},
	})
}

// A 403 while re-fetching a search hit is not hidden: the read fails.
func TestEntitiesDataSource_HydrationPermissionDenied(t *testing.T) {
	providerConfig := entityTestServer(t,
		entitySearchRoute(loadTestFile(t, entityTestDataDir, entitySearchNoAspects)),
		entityGetRoute("/api/v3/entities/{id}", entityForbiddenBody, http.StatusForbidden))

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{{
			Config: providerConfig + fmt.Sprintf(`
data "turbonomic_entities" "test" {
  display_name = %q
  class_name   = "VirtualMachine"
}
`, entityTestDisplayName),
			ExpectError: regexp.MustCompile(`permission denied`),
		}},
	})
}

// A 200 response that is not valid JSON is a warning and an empty list.
func TestEntitiesDataSource_MalformedResponseReturnsEmpty(t *testing.T) {
	providerConfig := entityTestServer(t, entitySearchRoute(`not json`))

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{{
			Config: providerConfig + `
data "turbonomic_entities" "test" {
  class_name = "VirtualMachine"
}
`,
			Check: resource.TestCheckResourceAttr(entitiesDataSourceRef, "entities.#", "0"),
		}},
	})
}

// entityPagedSearchServer serves GET /search from pages keyed by the cursor
// query parameter ("" for the first request). nextCursor maps a cursor to the
// X-Next-Cursor header returned with that page.
func entityPagedSearchServer(t *testing.T, pages, nextCursor map[string]string) string {
	t.Helper()
	providerConfig, _ := entityPagedSearchServerWithLog(t, pages, nextCursor)
	return providerConfig
}

// entityPagedSearchServerWithLog is entityPagedSearchServer that also returns
// the recorded requests.
func entityPagedSearchServerWithLog(t *testing.T, pages, nextCursor map[string]string) (string, *entityRequestLog) {
	t.Helper()
	return entityRecordingServer(t, func(w http.ResponseWriter, r *http.Request) {
		cursor := r.URL.Query().Get("cursor")
		body, ok := pages[cursor]
		if !ok {
			http.Error(w, "unknown cursor "+cursor, http.StatusBadRequest)
			return
		}
		if next := nextCursor[cursor]; next != "" {
			w.Header().Set("X-Next-Cursor", next)
		}
		_, _ = fmt.Fprint(w, body)
	})
}

// entitySearchCursors counts the search requests by cursor value ("" for the
// first page).
func entitySearchCursors(searches []entityRequest) map[string]int {
	counts := map[string]int{}
	for _, r := range searches {
		counts[r.Query.Get("cursor")]++
	}
	return counts
}

func entityPageBody(uuid, name string) string {
	return fmt.Sprintf(`[{"uuid":%q,"displayName":%q,"className":"VirtualMachine","environmentType":"ONPREM","state":"ACTIVE"}]`, uuid, name)
}

// Results from every page are returned.
func TestEntitiesDataSource_Pagination(t *testing.T) {
	providerConfig, requests := entityPagedSearchServerWithLog(t,
		map[string]string{
			"":   entityPageBody("1", "vm-a"),
			"c2": entityPageBody("2", "vm-b"),
			"c3": entityPageBody("3", "vm-c"),
		},
		map[string]string{"": "c2", "c2": "c3"})

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{{
			Config: providerConfig + `
data "turbonomic_entities" "test" {
  class_name = "VirtualMachine"
}
`,
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(entitiesDataSourceRef, "entities.#", "3"),
				resource.TestCheckResourceAttr(entitiesDataSourceRef, "entities.0.uuid", "1"),
				resource.TestCheckResourceAttr(entitiesDataSourceRef, "entities.1.uuid", "2"),
				resource.TestCheckResourceAttr(entitiesDataSourceRef, "entities.2.uuid", "3"),
			),
		}},
	})

	// The first request has no cursor; each next page asks for the cursor the
	// server returned, and the filters are repeated on every page.
	searches := requests.get("/api/v3/search")
	cursors := entitySearchCursors(searches)
	if len(cursors) != 3 || cursors[""] == 0 || cursors[""] != cursors["c2"] || cursors[""] != cursors["c3"] {
		t.Errorf("search cursors = %v, want one request per page for each read", cursors)
	}
	assertEntityParam(t, searches, "types", "VirtualMachine")
	assertEntityParam(t, searches, "q", "")
}

// A server that keeps returning the cursor it was given must not loop forever.
func TestEntitiesDataSource_RepeatedCursorStops(t *testing.T) {
	providerConfig := entityPagedSearchServer(t,
		map[string]string{
			"":   entityPageBody("1", "vm-a"),
			"c2": entityPageBody("2", "vm-b"),
		},
		map[string]string{"": "c2", "c2": "c2"})

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{{
			Config: providerConfig + `
data "turbonomic_entities" "test" {
  class_name = "VirtualMachine"
}
`,
			Check: resource.TestCheckResourceAttr(entitiesDataSourceRef, "entities.#", "2"),
		}},
	})
}

// A cursor cycle longer than one page (c2 -> c3 -> c2) must not loop forever.
func TestEntitiesDataSource_CursorCycleStops(t *testing.T) {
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
data "turbonomic_entities" "test" {
  class_name = "VirtualMachine"
}
`,
			Check: resource.TestCheckResourceAttr(entitiesDataSourceRef, "entities.#", "3"),
		}},
	})

	// Every read makes exactly one pass over the three pages.
	cursors := entitySearchCursors(requests.get("/api/v3/search"))
	if len(cursors) != 3 || cursors[""] == 0 || cursors[""] != cursors["c2"] || cursors[""] != cursors["c3"] {
		t.Errorf("search cursors = %v, want one request per page for each read", cursors)
	}
}

// The search request carries the filters the user set and nothing else.
func TestEntitiesDataSource_SearchRequestParameters(t *testing.T) {
	providerConfig, requests := entityRecordingServer(t, nil,
		entitySearchRoute(loadTestFile(t, entityTestDataDir, entitySearchSingleFile)))

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{{
			Config: providerConfig + fmt.Sprintf(`
data "turbonomic_entities" "test" {
  display_name = %q
  class_name   = "VirtualMachine"
}
`, entityTestDisplayName),
			Check: resource.TestCheckResourceAttr(entitiesDataSourceRef, "entities.#", "1"),
		}},
	})

	searches := requests.get("/api/v3/search")
	requireEntityRequests(t, searches, "GET /search")
	assertEntityParam(t, searches, "q", entityTestDisplayName)
	assertEntityParam(t, searches, "types", "VirtualMachine")
	assertEntityParam(t, searches, "cursor", "")
}

func TestEntitiesDataSource_EmptyStringValidation(t *testing.T) {
	providerConfig := entityTestServer(t)
	tooShort := regexp.MustCompile(`(?s)string\s+length\s+must\s+be\s+at\s+least\s+1`)

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: providerConfig + `
data "turbonomic_entities" "test" {
  display_name = ""
  class_name   = "VirtualMachine"
}
`,
				ExpectError: tooShort,
			},
			{
				Config: providerConfig + `
data "turbonomic_entities" "test" {
  display_name = "vm"
  class_name   = ""
}
`,
				ExpectError: tooShort,
			},
		},
	})
}

// limit stops the search once enough matches are found: later pages are not requested.
func TestEntitiesDataSource_Limit(t *testing.T) {
	providerConfig, requests := entityPagedSearchServerWithLog(t,
		map[string]string{
			"":   entityPageBody("1", "vm-a"),
			"c2": entityPageBody("2", "vm-b"),
			"c3": entityPageBody("3", "vm-c"),
		},
		map[string]string{"": "c2", "c2": "c3"})

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{{
			Config: providerConfig + `
data "turbonomic_entities" "test" {
  class_name = "VirtualMachine"
  limit      = 2
}
`,
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(entitiesDataSourceRef, "limit", "2"),
				resource.TestCheckResourceAttr(entitiesDataSourceRef, "entities.#", "2"),
				resource.TestCheckResourceAttr(entitiesDataSourceRef, "entities.0.uuid", "1"),
				resource.TestCheckResourceAttr(entitiesDataSourceRef, "entities.1.uuid", "2"),
			),
		}},
	})

	if cursors := entitySearchCursors(requests.get("/api/v3/search")); cursors["c3"] != 0 {
		t.Errorf("search cursors = %v, want the third page not to be requested", cursors)
	}
}

// A limit above the number of matches returns everything.
func TestEntitiesDataSource_LimitAboveMatches(t *testing.T) {
	providerConfig := entityPagedSearchServer(t,
		map[string]string{
			"":   entityPageBody("1", "vm-a"),
			"c2": entityPageBody("2", "vm-b"),
		},
		map[string]string{"": "c2"})

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{{
			Config: providerConfig + `
data "turbonomic_entities" "test" {
  class_name = "VirtualMachine"
  limit      = 10
}
`,
			Check: resource.TestCheckResourceAttr(entitiesDataSourceRef, "entities.#", "2"),
		}},
	})
}

func TestEntitiesDataSource_LimitValidation(t *testing.T) {
	providerConfig := entityTestServer(t)

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{{
			Config: providerConfig + `
data "turbonomic_entities" "test" {
  class_name = "VirtualMachine"
  limit      = 0
}
`,
			ExpectError: regexp.MustCompile(`(?s)must\s+be\s+at\s+least\s+1`),
		}},
	})
}

// A search that outlives timeouts.read fails the read with a timeout error.
func TestEntitiesDataSource_ReadTimeout(t *testing.T) {
	providerConfig, _ := entityRecordingServer(t, func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(time.Second)
		_, _ = fmt.Fprint(w, entityPageBody("1", "vm-a"))
	})

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{{
			Config: providerConfig + `
data "turbonomic_entities" "test" {
  class_name = "VirtualMachine"
  timeouts = {
    read = "100ms"
  }
}
`,
			ExpectError: regexp.MustCompile(`(?s)timed\s+out\s+while\s+searching\s+entities`),
		}},
	})
}
