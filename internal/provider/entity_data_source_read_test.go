// Copyright (c) IBM Corporation
// SPDX-License-Identifier: Apache-2.0

package provider

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	v2 "github.com/IBM/turbonomic-go-client/v2"
)

// These tests call Read directly so they can assert on the diagnostics, which
// resource.Test checks cannot see. The diagnostics are what tells a user
// whether nothing matched, several entities matched, or the request failed.

func entityTestV2Client(t *testing.T, server *httptest.Server) *v2.Client {
	t.Helper()
	client, err := v2.NewClientWithHTTPClient(
		server.Client(),
		strings.TrimPrefix(server.URL, "https://"),
		v2.ApiInfo{ApiOrigin: "terraform-provider-test", Version: "test"},
	)
	if err != nil {
		t.Fatalf("create v2 client: %v", err)
	}
	return client
}

// readDataSource calls ds.Read with the given string attributes configured and
// every other attribute null.
func readDataSource(t *testing.T, ds datasource.DataSource, config map[string]string) datasource.ReadResponse {
	t.Helper()
	ctx := context.Background()

	var schemaResp datasource.SchemaResponse
	ds.Schema(ctx, datasource.SchemaRequest{}, &schemaResp)
	objType, ok := schemaResp.Schema.Type().TerraformType(ctx).(tftypes.Object)
	if !ok {
		t.Fatalf("schema type is not an object")
	}

	values := make(map[string]tftypes.Value, len(objType.AttributeTypes))
	for name, typ := range objType.AttributeTypes {
		values[name] = tftypes.NewValue(typ, nil)
	}
	for name, value := range config {
		values[name] = tftypes.NewValue(tftypes.String, value)
	}

	req := datasource.ReadRequest{Config: tfsdk.Config{Schema: schemaResp.Schema, Raw: tftypes.NewValue(objType, values)}}
	resp := datasource.ReadResponse{State: tfsdk.State{Schema: schemaResp.Schema, Raw: tftypes.NewValue(objType, nil)}}
	ds.Read(ctx, req, &resp)
	return resp
}

// onlyDiagnostic fails unless diags holds exactly one diagnostic, and returns it.
func onlyDiagnostic(t *testing.T, diags diag.Diagnostics) diag.Diagnostic {
	t.Helper()
	if len(diags) != 1 {
		t.Fatalf("got %d diagnostics, want exactly 1: %v", len(diags), diags)
	}
	return diags[0]
}

func assertDiagnostic(t *testing.T, d diag.Diagnostic, severity diag.Severity, summary string, detailParts ...string) {
	t.Helper()
	if d.Severity() != severity {
		t.Errorf("severity = %v, want %v (summary %q)", d.Severity(), severity, d.Summary())
	}
	if d.Summary() != summary {
		t.Errorf("summary = %q, want %q", d.Summary(), summary)
	}
	for _, part := range detailParts {
		if !strings.Contains(d.Detail(), part) {
			t.Errorf("detail %q does not contain %q", d.Detail(), part)
		}
	}
}

func TestEntityDataSourceRead_Diagnostics(t *testing.T) {
	serverError := `{"message":"internal error"}`

	tests := []struct {
		name         string
		noClient     bool
		search       string // GET /search response body, "" for none
		searchCode   int
		get          string // GET /entities/{id} response body, "" for none
		getCode      int
		config       map[string]string
		wantSeverity diag.Severity
		wantSummary  string
		wantDetail   []string
	}{
		{
			name:         "not found by search",
			search:       entityEmptySearchResult,
			searchCode:   http.StatusOK,
			config:       map[string]string{"display_name": "does-not-exist", "class_name": "VirtualMachine"},
			wantSeverity: diag.SeverityWarning,
			wantSummary:  "entity with matching criteria not found",
			wantDetail:   []string{`display_name="does-not-exist"`, `class_name="VirtualMachine"`, "all attributes are null"},
		},
		{
			name:         "not found by uuid",
			get:          entityNotFoundBody,
			getCode:      http.StatusNotFound,
			config:       map[string]string{"uuid": "0000"},
			wantSeverity: diag.SeverityWarning,
			wantSummary:  "entity with matching criteria not found",
			wantDetail:   []string{`uuid="0000"`},
		},
		{
			name:         "ambiguous by display name",
			search:       loadTestFile(t, entityTestDataDir, entitySearchMultiple),
			searchCode:   http.StatusOK,
			config:       map[string]string{"display_name": "payment-service"},
			wantSeverity: diag.SeverityWarning,
			wantSummary:  "multiple entities match, returning null",
			wantDetail:   []string{"2 entities match", "set class_name as well", "uuid 75923190000001", "uuid 75923190000002"},
		},
		{
			name:         "ambiguous by display name and class",
			search:       loadTestFile(t, entityTestDataDir, entitySearchDuplicates),
			searchCode:   http.StatusOK,
			config:       map[string]string{"display_name": "vm-dup", "class_name": "VirtualMachine"},
			wantSeverity: diag.SeverityWarning,
			wantSummary:  "multiple entities match, returning null",
			wantDetail:   []string{"2 entities match", "set uuid to select a single entity"},
		},
		{
			name:         "search server error",
			search:       serverError,
			searchCode:   http.StatusInternalServerError,
			config:       map[string]string{"class_name": "VirtualMachine"},
			wantSeverity: diag.SeverityWarning,
			wantSummary:  "error while getting an entity",
			wantDetail:   []string{"searching entities", "status 500", "returning null"},
		},
		{
			name:         "get server error",
			get:          serverError,
			getCode:      http.StatusInternalServerError,
			config:       map[string]string{"uuid": "75923190000001"},
			wantSeverity: diag.SeverityWarning,
			wantSummary:  "error while getting an entity",
			wantDetail:   []string{"reading entity 75923190000001", "status 500", "returning null"},
		},
		{
			name:         "search forbidden",
			search:       entityForbiddenBody,
			searchCode:   http.StatusForbidden,
			config:       map[string]string{"class_name": "VirtualMachine"},
			wantSeverity: diag.SeverityError,
			wantSummary:  "permission denied",
			wantDetail:   []string{"searching entities", "status 403"},
		},
		{
			name:         "get unauthorized",
			get:          entityForbiddenBody,
			getCode:      http.StatusUnauthorized,
			config:       map[string]string{"uuid": "75923190000001"},
			wantSeverity: diag.SeverityError,
			wantSummary:  "permission denied",
			wantDetail:   []string{"reading entity 75923190000001", "status 401"},
		},
		{
			name:         "client not configured",
			noClient:     true,
			config:       map[string]string{"class_name": "VirtualMachine"},
			wantSeverity: diag.SeverityWarning,
			wantSummary:  "error while getting an entity",
			wantDetail:   []string{"client is not configured", "all attributes are null"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ds := &entityDataSource{}
			if !tc.noClient {
				var routes []MockRoute
				if tc.get != "" {
					routes = append(routes, entityGetRoute("/api/v3/entities/{id}", tc.get, tc.getCode))
				}
				server, _ := newEntityServer(t, func(w http.ResponseWriter, _ *http.Request) {
					w.WriteHeader(tc.searchCode)
					_, _ = w.Write([]byte(tc.search))
				}, routes...)
				ds.client = entityTestV2Client(t, server)
			}

			resp := readDataSource(t, ds, tc.config)

			assertDiagnostic(t, onlyDiagnostic(t, resp.Diagnostics), tc.wantSeverity, tc.wantSummary, tc.wantDetail...)

			if tc.wantSeverity == diag.SeverityError {
				return
			}
			// Warnings leave the result null, so nothing downstream can use it.
			var id types.String
			resp.Diagnostics.Append(resp.State.GetAttribute(context.Background(), path.Root("id"), &id)...)
			if resp.Diagnostics.HasError() {
				t.Fatalf("read state: %v", resp.Diagnostics)
			}
			if !id.IsNull() {
				t.Errorf("id = %v, want null", id)
			}
		})
	}
}

// A successful lookup raises no diagnostics at all.
func TestEntityDataSourceRead_NoDiagnosticsOnSuccess(t *testing.T) {
	server, _ := newEntityServer(t, nil,
		entityGetRoute("/api/v3/entities/{id}", loadTestFile(t, entityTestDataDir, entityVMFile), http.StatusOK))
	ds := &entityDataSource{client: entityTestV2Client(t, server)}

	resp := readDataSource(t, ds, map[string]string{"uuid": entityTestUUID})

	if len(resp.Diagnostics) != 0 {
		t.Fatalf("got diagnostics %v, want none", resp.Diagnostics)
	}
	var id types.String
	resp.Diagnostics.Append(resp.State.GetAttribute(context.Background(), path.Root("id"), &id)...)
	if id.ValueString() != entityTestUUID {
		t.Errorf("id = %q, want %q", id.ValueString(), entityTestUUID)
	}
}

func TestEntitiesDataSourceRead_Diagnostics(t *testing.T) {
	tests := []struct {
		name         string
		noClient     bool
		search       string
		searchCode   int
		wantSeverity diag.Severity
		wantSummary  string
		wantDetail   []string
		wantNoDiags  bool
	}{
		{
			name:        "no match is not a diagnostic",
			search:      entityEmptySearchResult,
			searchCode:  http.StatusOK,
			wantNoDiags: true,
		},
		{
			name:         "server error",
			search:       `{"message":"internal error"}`,
			searchCode:   http.StatusInternalServerError,
			wantSeverity: diag.SeverityWarning,
			wantSummary:  "error while getting an entity",
			wantDetail:   []string{"searching entities", "status 500"},
		},
		{
			name:         "malformed response",
			search:       `not json`,
			searchCode:   http.StatusOK,
			wantSeverity: diag.SeverityWarning,
			wantSummary:  "error while getting an entity",
			wantDetail:   []string{"searching entities"},
		},
		{
			name:         "forbidden",
			search:       entityForbiddenBody,
			searchCode:   http.StatusForbidden,
			wantSeverity: diag.SeverityError,
			wantSummary:  "permission denied",
			wantDetail:   []string{"searching entities", "status 403"},
		},
		{
			name:         "client not configured",
			noClient:     true,
			wantSeverity: diag.SeverityWarning,
			wantSummary:  "error while getting entities",
			wantDetail:   []string{"client is not configured", "empty list"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ds := &entitiesDataSource{}
			if !tc.noClient {
				server, _ := newEntityServer(t, func(w http.ResponseWriter, _ *http.Request) {
					w.WriteHeader(tc.searchCode)
					_, _ = w.Write([]byte(tc.search))
				})
				ds.client = entityTestV2Client(t, server)
			}

			resp := readDataSource(t, ds, map[string]string{"class_name": "VirtualMachine"})

			if tc.wantNoDiags {
				if len(resp.Diagnostics) != 0 {
					t.Fatalf("got diagnostics %v, want none", resp.Diagnostics)
				}
			} else {
				assertDiagnostic(t, onlyDiagnostic(t, resp.Diagnostics), tc.wantSeverity, tc.wantSummary, tc.wantDetail...)
			}

			if tc.wantSeverity == diag.SeverityError {
				return
			}
			// A failed or empty search leaves an empty list, not null.
			var entities types.List
			resp.Diagnostics.Append(resp.State.GetAttribute(context.Background(), path.Root("entities"), &entities)...)
			if resp.Diagnostics.HasError() {
				t.Fatalf("read state: %v", resp.Diagnostics)
			}
			if entities.IsNull() || len(entities.Elements()) != 0 {
				t.Errorf("entities = %v, want an empty list", entities)
			}
		})
	}
}
