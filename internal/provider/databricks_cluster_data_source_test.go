// Copyright (c) IBM Corporation
// SPDX-License-Identifier: Apache-2.0

package provider

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	turboclient "github.com/IBM/turbonomic-go-client"
	"github.com/IBM/turbonomic-go-client/api/generated"
)

const (
	databricksTestDataDir       = "databricks_cluster_data_source"
	databricksTargetsFile       = "targets.json"
	databricksTargetFile        = "target_workspace.json"
	databricksSearchClusterFile = "search_cluster.json"
	databricksSearchSingleFile  = "search_single_node.json"
	databricksDriverScaleFile   = "action_driver_scale.json"
	databricksWorkersScaleFile  = "action_workers_scale.json"
	databricksWorkersCountFile  = "action_workers_count.json"
	databricksDataSourceRef     = "data.turbonomic_databricks_cluster.test"
	databricksTestWorkspaceURL  = "https://adb-1234567890123456.7.azuredatabricks.net/"

	databricksDriverEntityUUID  = "74000000000001"
	databricksWorkersEntityUUID = "74000000000002"
	databricksSingleNodeUUID    = "74000000000011"
)

const databricksClusterConfig = `
data "turbonomic_databricks_cluster" "test" {
	workspace_url = %q
	cluster_name  = %q
}
`

// databricksActionFixture loads the actions fixture of a test. The shared empty response lives in
// the testdata root, all other fixtures in the databricks test data directory.
func databricksActionFixture(t *testing.T, file string) string {
	t.Helper()
	if file == emptyActionRespTestData {
		return loadTestFile(t, file)
	}
	return loadTestFile(t, databricksTestDataDir, file)
}

// databricksMockRoutes builds the mock routes of a Databricks cluster read: the workspace targets,
// the VM spec search and the pending actions of the driver and workers specs.
func databricksMockRoutes(t *testing.T, searchFile, driverActionsFile, workersActionsFile string) []MockRoute {
	t.Helper()
	return append([]MockRoute{
		{
			Method:       http.MethodGet,
			Path:         "/api/v3/targets",
			ResponseBody: loadTestFile(t, databricksTestDataDir, databricksTargetsFile),
			ResponseCode: http.StatusOK,
		},
		{
			Method:       http.MethodGet,
			Path:         "/api/v3/targets/{id}",
			ResponseBody: loadTestFile(t, databricksTestDataDir, databricksTargetFile),
			ResponseCode: http.StatusOK,
		},
		{
			Method:       http.MethodPost,
			Path:         "/api/v3/search",
			ResponseBody: loadTestFile(t, databricksTestDataDir, searchFile),
			ResponseCode: http.StatusOK,
		},
		{
			Method:       http.MethodPost,
			Path:         "/api/v3/entities/" + databricksDriverEntityUUID + "/actions",
			ResponseBody: databricksActionFixture(t, driverActionsFile),
			ResponseCode: http.StatusOK,
		},
		{
			Method:       http.MethodPost,
			Path:         "/api/v3/entities/" + databricksWorkersEntityUUID + "/actions",
			ResponseBody: databricksActionFixture(t, workersActionsFile),
			ResponseCode: http.StatusOK,
		},
		{
			// actions of any other entity, for example the single node spec
			Method:       http.MethodPost,
			Path:         "/api/v3/entities/{id}/actions",
			ResponseBody: loadTestFile(t, emptyActionRespTestData),
			ResponseCode: http.StatusOK,
		},
	}, LoginAndTagRoutes(t)...)
}

func runDatabricksClusterTest(t *testing.T, routes []MockRoute, workspaceURL, clusterName string, checks resource.TestCheckFunc) {
	t.Helper()
	mockServer := mockTurboServer(t, routes)
	providerConfig := fmt.Sprintf(config, strings.TrimPrefix(mockServer.URL, "https://"))
	dsConfig := fmt.Sprintf(databricksClusterConfig, workspaceURL, clusterName)

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: providerConfig + dsConfig,
				Check:  checks,
			},
		},
	})
}

// TestDatabricksClusterTypeRecommendation verifies that the driver and worker node types come from
// the SCALE actions of the driver and workers specs, while the worker counts stay unchanged.
func TestDatabricksClusterTypeRecommendation(t *testing.T) {
	routes := databricksMockRoutes(t, databricksSearchClusterFile, databricksDriverScaleFile, databricksWorkersScaleFile)

	runDatabricksClusterTest(t, routes, databricksTestWorkspaceURL, "etl-cluster",
		resource.ComposeAggregateTestCheckFunc(
			resource.TestCheckResourceAttr(databricksDataSourceRef, "driver_entity_uuid", databricksDriverEntityUUID),
			resource.TestCheckResourceAttr(databricksDataSourceRef, "workers_entity_uuid", databricksWorkersEntityUUID),
			resource.TestCheckResourceAttr(databricksDataSourceRef, "current_driver_type", "Standard_DS4_v2"),
			resource.TestCheckResourceAttr(databricksDataSourceRef, "current_node_type", "Standard_DS3_v2"),
			resource.TestCheckResourceAttr(databricksDataSourceRef, "current_min_workers", "2"),
			resource.TestCheckResourceAttr(databricksDataSourceRef, "current_max_workers", "8"),
			resource.TestCheckResourceAttr(databricksDataSourceRef, "new_driver_type", "Standard_DS3_v2"),
			resource.TestCheckResourceAttr(databricksDataSourceRef, "new_node_type", "Standard_DS5_v2"),
			resource.TestCheckResourceAttr(databricksDataSourceRef, "new_min_workers", "2"),
			resource.TestCheckResourceAttr(databricksDataSourceRef, "new_max_workers", "8"),
		))
}

// TestDatabricksClusterWorkerCountRecommendation verifies that a worker count action shifts the
// minimum and maximum number of workers (4 -> 3 is a change of -1).
func TestDatabricksClusterWorkerCountRecommendation(t *testing.T) {
	routes := databricksMockRoutes(t, databricksSearchClusterFile, emptyActionRespTestData, databricksWorkersCountFile)

	runDatabricksClusterTest(t, routes, databricksTestWorkspaceURL, "etl-cluster",
		resource.ComposeAggregateTestCheckFunc(
			resource.TestCheckResourceAttr(databricksDataSourceRef, "new_driver_type", "Standard_DS4_v2"),
			resource.TestCheckResourceAttr(databricksDataSourceRef, "new_node_type", "Standard_DS3_v2"),
			resource.TestCheckResourceAttr(databricksDataSourceRef, "new_min_workers", "1"),
			resource.TestCheckResourceAttr(databricksDataSourceRef, "new_max_workers", "7"),
		))
}

// TestDatabricksClusterNoActions verifies the fallback to the current settings.
func TestDatabricksClusterNoActions(t *testing.T) {
	routes := databricksMockRoutes(t, databricksSearchClusterFile, emptyActionRespTestData, emptyActionRespTestData)

	runDatabricksClusterTest(t, routes, databricksTestWorkspaceURL, "etl-cluster",
		resource.ComposeAggregateTestCheckFunc(
			resource.TestCheckResourceAttr(databricksDataSourceRef, "new_driver_type", "Standard_DS4_v2"),
			resource.TestCheckResourceAttr(databricksDataSourceRef, "new_node_type", "Standard_DS3_v2"),
			resource.TestCheckResourceAttr(databricksDataSourceRef, "new_min_workers", "2"),
			resource.TestCheckResourceAttr(databricksDataSourceRef, "new_max_workers", "8"),
		))
}

// TestDatabricksClusterWorkspaceURLNormalization verifies that case and the trailing slash of the
// workspace URL do not matter.
func TestDatabricksClusterWorkspaceURLNormalization(t *testing.T) {
	routes := databricksMockRoutes(t, databricksSearchClusterFile, emptyActionRespTestData, emptyActionRespTestData)

	runDatabricksClusterTest(t, routes, "HTTPS://ADB-1234567890123456.7.AZUREDATABRICKS.NET", "etl-cluster",
		resource.TestCheckResourceAttr(databricksDataSourceRef, "driver_entity_uuid", databricksDriverEntityUUID))
}

// runDatabricksClusterTestWithoutWorkspace runs the data source with only cluster_name set.
func runDatabricksClusterTestWithoutWorkspace(t *testing.T, routes []MockRoute, clusterName string, checks resource.TestCheckFunc) {
	t.Helper()
	mockServer := mockTurboServer(t, routes)
	providerConfig := fmt.Sprintf(config, strings.TrimPrefix(mockServer.URL, "https://"))

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: providerConfig + fmt.Sprintf(`data "turbonomic_databricks_cluster" "test" {
	cluster_name = %q
}`, clusterName),
				Check: checks,
			},
		},
	})
}

// TestDatabricksClusterWithoutWorkspaceURL verifies that a cluster name that is unique among the
// Databricks workspaces is found without workspace_url.
func TestDatabricksClusterWithoutWorkspaceURL(t *testing.T) {
	routes := databricksMockRoutes(t, databricksSearchSingleFile, emptyActionRespTestData, emptyActionRespTestData)

	runDatabricksClusterTestWithoutWorkspace(t, routes, "solo-cluster",
		resource.ComposeAggregateTestCheckFunc(
			resource.TestCheckResourceAttr(databricksDataSourceRef, "driver_entity_uuid", databricksSingleNodeUUID),
			resource.TestCheckResourceAttr(databricksDataSourceRef, "workspace_url", databricksTestWorkspaceURL),
		))
}

// TestDatabricksClusterWithoutWorkspaceURLAmbiguous verifies that a cluster name that exists in
// several workspaces does not fail the read when workspace_url is not set.
func TestDatabricksClusterWithoutWorkspaceURLAmbiguous(t *testing.T) {
	routes := databricksMockRoutes(t, databricksSearchClusterFile, emptyActionRespTestData, emptyActionRespTestData)

	runDatabricksClusterTestWithoutWorkspace(t, routes, "etl-cluster",
		resource.TestCheckNoResourceAttr(databricksDataSourceRef, "driver_entity_uuid"))
}

// TestDatabricksClusterSingleNode verifies a cluster without workers: the driver is the only node.
func TestDatabricksClusterSingleNode(t *testing.T) {
	routes := databricksMockRoutes(t, databricksSearchSingleFile, emptyActionRespTestData, emptyActionRespTestData)

	runDatabricksClusterTest(t, routes, databricksTestWorkspaceURL, "solo-cluster",
		resource.ComposeAggregateTestCheckFunc(
			resource.TestCheckResourceAttr(databricksDataSourceRef, "driver_entity_uuid", databricksSingleNodeUUID),
			resource.TestCheckResourceAttr(databricksDataSourceRef, "workers_entity_uuid", ""),
			resource.TestCheckResourceAttr(databricksDataSourceRef, "current_driver_type", "Standard_DS4_v2"),
			resource.TestCheckResourceAttr(databricksDataSourceRef, "current_node_type", "Standard_DS4_v2"),
			resource.TestCheckResourceAttr(databricksDataSourceRef, "current_min_workers", "0"),
			resource.TestCheckResourceAttr(databricksDataSourceRef, "current_max_workers", "0"),
			resource.TestCheckResourceAttr(databricksDataSourceRef, "new_driver_type", "Standard_DS4_v2"),
			resource.TestCheckResourceAttr(databricksDataSourceRef, "new_node_type", "Standard_DS4_v2"),
			resource.TestCheckResourceAttr(databricksDataSourceRef, "new_min_workers", "0"),
			resource.TestCheckResourceAttr(databricksDataSourceRef, "new_max_workers", "0"),
		))
}

// TestDatabricksClusterNotFound verifies that an unknown cluster does not fail the read.
func TestDatabricksClusterNotFound(t *testing.T) {
	routes := databricksMockRoutes(t, databricksSearchClusterFile, emptyActionRespTestData, emptyActionRespTestData)

	runDatabricksClusterTest(t, routes, databricksTestWorkspaceURL, "does-not-exist",
		resource.ComposeAggregateTestCheckFunc(
			resource.TestCheckNoResourceAttr(databricksDataSourceRef, "driver_entity_uuid"),
			resource.TestCheckNoResourceAttr(databricksDataSourceRef, "new_driver_type"),
			resource.TestCheckNoResourceAttr(databricksDataSourceRef, "new_min_workers"),
		))
}

// TestDatabricksClusterDefaultDriverType verifies that the default driver type entered by the user
// is returned when Turbonomic has no data (and so no action) for the cluster.
func TestDatabricksClusterDefaultDriverType(t *testing.T) {
	routes := databricksMockRoutes(t, databricksSearchClusterFile, emptyActionRespTestData, emptyActionRespTestData)
	mockServer := mockTurboServer(t, routes)
	providerConfig := fmt.Sprintf(config, strings.TrimPrefix(mockServer.URL, "https://"))

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: providerConfig + `data "turbonomic_databricks_cluster" "test" {
	cluster_name        = "does-not-exist"
	default_driver_type = "Standard_DS3_v2"
}`,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(databricksDataSourceRef, "current_driver_type", "Standard_DS3_v2"),
					resource.TestCheckResourceAttr(databricksDataSourceRef, "new_driver_type", "Standard_DS3_v2"),
					resource.TestCheckNoResourceAttr(databricksDataSourceRef, "driver_entity_uuid"),
				),
			},
		},
	})
}

// TestDatabricksClusterWorkspaceNotFound verifies that an unknown workspace does not fail the read.
func TestDatabricksClusterWorkspaceNotFound(t *testing.T) {
	routes := databricksMockRoutes(t, databricksSearchClusterFile, emptyActionRespTestData, emptyActionRespTestData)

	runDatabricksClusterTest(t, routes, "https://adb-0000000000000000.0.azuredatabricks.net/", "etl-cluster",
		resource.ComposeAggregateTestCheckFunc(
			resource.TestCheckNoResourceAttr(databricksDataSourceRef, "driver_entity_uuid"),
			resource.TestCheckNoResourceAttr(databricksDataSourceRef, "new_driver_type"),
		))
}

// TestDatabricksClusterTagsBothDriverAndWorkers verifies that both driver and workers specs are tagged
// for a multi-node cluster.
func TestDatabricksClusterTagsBothDriverAndWorkers(t *testing.T) {
	var driverTagged, workersTagged bool
	tagRoutes := []MockRoute{
		{
			Method:       http.MethodPost,
			Path:         "/api/v3/login",
			ResponseCode: http.StatusOK,
			ResponseBody: `{"status":"ok"}`,
		},
		{
			Method:       http.MethodGet,
			Path:         "/api/v3/entities/{id}/tags",
			ResponseCode: http.StatusOK,
			ResponseBody: "[]",
		},
		{
			Method: http.MethodPost,
			Path:   "/api/v3/entities/" + databricksDriverEntityUUID + "/tags",
			ResponseFunc: func(w http.ResponseWriter, r *http.Request) {
				driverTagged = true
				w.WriteHeader(http.StatusOK)
				_, _ = fmt.Fprint(w, loadTestFile(t, entityTagTestDataBaseDir, entityTagRespTestData))
			},
		},
		{
			Method: http.MethodPost,
			Path:   "/api/v3/entities/" + databricksWorkersEntityUUID + "/tags",
			ResponseFunc: func(w http.ResponseWriter, r *http.Request) {
				workersTagged = true
				w.WriteHeader(http.StatusOK)
				_, _ = fmt.Fprint(w, loadTestFile(t, entityTagTestDataBaseDir, entityTagRespTestData))
			},
		},
	}

	baseRoutes := []MockRoute{
		{
			Method:       http.MethodGet,
			Path:         "/api/v3/targets",
			ResponseBody: loadTestFile(t, databricksTestDataDir, databricksTargetsFile),
			ResponseCode: http.StatusOK,
		},
		{
			Method:       http.MethodGet,
			Path:         "/api/v3/targets/{id}",
			ResponseBody: loadTestFile(t, databricksTestDataDir, databricksTargetFile),
			ResponseCode: http.StatusOK,
		},
		{
			Method:       http.MethodPost,
			Path:         "/api/v3/search",
			ResponseBody: loadTestFile(t, databricksTestDataDir, databricksSearchClusterFile),
			ResponseCode: http.StatusOK,
		},
		{
			Method:       http.MethodPost,
			Path:         "/api/v3/entities/" + databricksDriverEntityUUID + "/actions",
			ResponseBody: databricksActionFixture(t, emptyActionRespTestData),
			ResponseCode: http.StatusOK,
		},
		{
			Method:       http.MethodPost,
			Path:         "/api/v3/entities/" + databricksWorkersEntityUUID + "/actions",
			ResponseBody: databricksActionFixture(t, emptyActionRespTestData),
			ResponseCode: http.StatusOK,
		},
	}

	routes := append(baseRoutes, tagRoutes...)
	runDatabricksClusterTest(t, routes, databricksTestWorkspaceURL, "etl-cluster",
		resource.ComposeAggregateTestCheckFunc(
			resource.TestCheckResourceAttr(databricksDataSourceRef, "driver_entity_uuid", databricksDriverEntityUUID),
			resource.TestCheckResourceAttr(databricksDataSourceRef, "workers_entity_uuid", databricksWorkersEntityUUID),
		))

	if !driverTagged {
		t.Errorf("expected driver spec %s to be tagged, but it was not", databricksDriverEntityUUID)
	}
	if !workersTagged {
		t.Errorf("expected workers spec %s to be tagged, but it was not", databricksWorkersEntityUUID)
	}
}

// TestDatabricksClusterSingleNodeTagsOnlyDriver verifies that for a single-node cluster only
// the driver spec is tagged and no worker spec tagging is attempted.
func TestDatabricksClusterSingleNodeTagsOnlyDriver(t *testing.T) {
	var driverTagged, otherTagged bool
	tagRoutes := []MockRoute{
		{
			Method:       http.MethodPost,
			Path:         "/api/v3/login",
			ResponseCode: http.StatusOK,
			ResponseBody: `{"status":"ok"}`,
		},
		{
			Method:       http.MethodGet,
			Path:         "/api/v3/entities/{id}/tags",
			ResponseCode: http.StatusOK,
			ResponseBody: "[]",
		},
		{
			Method: http.MethodPost,
			Path:   "/api/v3/entities/" + databricksSingleNodeUUID + "/tags",
			ResponseFunc: func(w http.ResponseWriter, r *http.Request) {
				driverTagged = true
				w.WriteHeader(http.StatusOK)
				_, _ = fmt.Fprint(w, loadTestFile(t, entityTagTestDataBaseDir, entityTagRespTestData))
			},
		},
		{
			Method: http.MethodPost,
			Path:   "/api/v3/entities/{id}/tags",
			ResponseFunc: func(w http.ResponseWriter, r *http.Request) {
				otherTagged = true
				w.WriteHeader(http.StatusOK)
				_, _ = fmt.Fprint(w, loadTestFile(t, entityTagTestDataBaseDir, entityTagRespTestData))
			},
		},
	}

	baseRoutes := []MockRoute{
		{
			Method:       http.MethodGet,
			Path:         "/api/v3/targets",
			ResponseBody: loadTestFile(t, databricksTestDataDir, databricksTargetsFile),
			ResponseCode: http.StatusOK,
		},
		{
			Method:       http.MethodGet,
			Path:         "/api/v3/targets/{id}",
			ResponseBody: loadTestFile(t, databricksTestDataDir, databricksTargetFile),
			ResponseCode: http.StatusOK,
		},
		{
			Method:       http.MethodPost,
			Path:         "/api/v3/search",
			ResponseBody: loadTestFile(t, databricksTestDataDir, databricksSearchSingleFile),
			ResponseCode: http.StatusOK,
		},
		{
			Method:       http.MethodPost,
			Path:         "/api/v3/entities/{id}/actions",
			ResponseBody: loadTestFile(t, emptyActionRespTestData),
			ResponseCode: http.StatusOK,
		},
	}

	routes := append(baseRoutes, tagRoutes...)
	runDatabricksClusterTest(t, routes, databricksTestWorkspaceURL, "solo-cluster",
		resource.ComposeAggregateTestCheckFunc(
			resource.TestCheckResourceAttr(databricksDataSourceRef, "driver_entity_uuid", databricksSingleNodeUUID),
			resource.TestCheckResourceAttr(databricksDataSourceRef, "workers_entity_uuid", ""),
		))

	if !driverTagged {
		t.Errorf("expected single node spec %s to be tagged, but it was not", databricksSingleNodeUUID)
	}
	if otherTagged {
		t.Errorf("unexpected tag call on another entity for single node cluster")
	}
}

func TestNormalizeWorkspaceURL(t *testing.T) {
	tests := map[string]string{
		"https://adb-1.2.azuredatabricks.net/":   "https://adb-1.2.azuredatabricks.net",
		"  HTTPS://ADB-1.2.AzureDatabricks.net ": "https://adb-1.2.azuredatabricks.net",
		"https://adb-1.2.azuredatabricks.net":    "https://adb-1.2.azuredatabricks.net",
		"":                                       "",
	}
	for in, want := range tests {
		if got := normalizeWorkspaceURL(in); got != want {
			t.Errorf("normalizeWorkspaceURL(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestShiftWorkerCount(t *testing.T) {
	tests := []struct {
		name    string
		current int64
		delta   int
		want    int64
	}{
		{"no change", 4, 0, 4},
		{"increase", 4, 2, 6},
		{"decrease", 4, -1, 3},
		{"never below one", 2, -5, 1},
		{"zero delta keeps zero", 0, 0, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := shiftWorkerCount(tt.current, tt.delta); got != tt.want {
				t.Errorf("shiftWorkerCount(%d, %d) = %d, want %d", tt.current, tt.delta, got, tt.want)
			}
		})
	}
}

func TestDatabricksRecommendation(t *testing.T) {
	str := func(s string) *string { return &s }
	entity := func(name string) *generated.ServiceEntityApiDTO {
		return &generated.ServiceEntityApiDTO{DisplayName: str(name)}
	}

	tests := []struct {
		name    string
		actions []generated.ActionApiDTO
		current string
		want    databricksSpecRecommendation
	}{
		{"no actions", nil, "Standard_DS3_v2", databricksSpecRecommendation{}},
		{
			"instance type change",
			[]generated.ActionApiDTO{{NewEntity: entity("Standard_DS5_v2")}},
			"Standard_DS3_v2",
			databricksSpecRecommendation{InstanceType: "Standard_DS5_v2"},
		},
		{
			"same instance type is ignored",
			[]generated.ActionApiDTO{{NewEntity: entity("Standard_DS3_v2")}},
			"Standard_DS3_v2",
			databricksSpecRecommendation{},
		},
		{
			"worker count change",
			[]generated.ActionApiDTO{{CurrentValue: str("4"), NewValue: str("6")}},
			"Standard_DS3_v2",
			databricksSpecRecommendation{CountDelta: 2},
		},
		{
			"tier uuids of an instance type change are not a worker count",
			[]generated.ActionApiDTO{{
				NewEntity:    entity("Standard_F4s"),
				CurrentValue: str("76333908268216"),
				NewValue:     str("76333909934512"),
			}},
			"Standard_D4ds_v5",
			databricksSpecRecommendation{InstanceType: "Standard_F4s"},
		},
		{
			"tier uuids without entities are not a worker count",
			[]generated.ActionApiDTO{{
				CurrentValue: str("76333908268216"),
				NewValue:     str("76333909934512"),
			}},
			"Standard_D4ds_v5",
			databricksSpecRecommendation{},
		},
		{
			"tier uuids of a current entity are not a worker count",
			[]generated.ActionApiDTO{{
				CurrentEntity: entity("Standard_D4ds_v5"),
				CurrentValue:  str("4"),
				NewValue:      str("6"),
			}},
			"Standard_D4ds_v5",
			databricksSpecRecommendation{},
		},
		{
			"decimal worker count",
			[]generated.ActionApiDTO{{CurrentValue: str("4.0"), NewValue: str("6.0")}},
			"Standard_DS3_v2",
			databricksSpecRecommendation{CountDelta: 2},
		},
		{
			"fractional and negative counts are ignored",
			[]generated.ActionApiDTO{{CurrentValue: str("4.5"), NewValue: str("-1")}},
			"Standard_DS3_v2",
			databricksSpecRecommendation{},
		},
		{
			"non numeric values are ignored",
			[]generated.ActionApiDTO{{CurrentValue: str("Standard_DS3_v2"), NewValue: str("Standard_DS5_v2")}},
			"Standard_DS3_v2",
			databricksSpecRecommendation{},
		},
		{
			"type and count change",
			[]generated.ActionApiDTO{
				{NewEntity: entity("Standard_DS5_v2")},
				{CurrentValue: str("4"), NewValue: str("3")},
			},
			"Standard_DS3_v2",
			databricksSpecRecommendation{InstanceType: "Standard_DS5_v2", CountDelta: -1},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := databricksRecommendation(tt.actions, tt.current); got != tt.want {
				t.Errorf("databricksRecommendation() = %+v, want %+v", got, tt.want)
			}
		})
	}
}

// TestFindDatabricksSpecDuplicateNames verifies the ambiguity handling for clusters sharing a name.
func TestFindDatabricksSpecDuplicateNames(t *testing.T) {
	const name = "duplicateName [Single Node]"
	const vendorIDFmt = "azure::DATABRICKS::WORKSPACE::1686791152781839::CLUSTER::%s::SINGLE_NODE"

	// build creates one spec per target UUID; clusterIDs[i] (when given) is put in the vendor id of spec i.
	build := func(targetUUIDs []string, clusterIDs []string) turboclient.SearchResults {
		results := make(turboclient.SearchResults, len(targetUUIDs))
		for i, target := range targetUUIDs {
			results[i].UUID = fmt.Sprintf("spec-%d", i)
			results[i].DisplayName = name
			results[i].DiscoveredBy.UUID = target
			results[i].DiscoveredBy.DisplayName = "cloud-int-ws"
			results[i].DiscoveredBy.Type = databricksWorkspaceTargetType
			if i < len(clusterIDs) {
				results[i].VendorIds = map[string]string{"vendor": fmt.Sprintf(vendorIDFmt, clusterIDs[i])}
			}
		}
		return results
	}
	ids := []string{"0518-055426-2t3btlma", "0518-055351-wnoozo2q"}

	t.Run("same workspace suggests cluster_id", func(t *testing.T) {
		mockClient := new(MockT8cClient)
		mockClient.On("SearchEntityByName", mock.Anything).Return(build([]string{"t1", "t1"}, ids), nil).Once()

		_, err := findDatabricksSpec(mockClient, name, "", "")
		if !assert.Error(t, err) {
			return
		}
		assert.Contains(t, err.Error(), "same databricks workspace")
		assert.Contains(t, err.Error(), "set cluster_id")
		assert.Contains(t, err.Error(), ids[0])
		assert.Contains(t, err.Error(), ids[1])
		assert.NotContains(t, err.Error(), "set workspace_url")
	})

	t.Run("same workspace without cluster ids suggests renaming", func(t *testing.T) {
		mockClient := new(MockT8cClient)
		mockClient.On("SearchEntityByName", mock.Anything).Return(build([]string{"t1", "t1"}, nil), nil).Once()

		_, err := findDatabricksSpec(mockClient, name, "", "")
		if !assert.Error(t, err) {
			return
		}
		assert.Contains(t, err.Error(), "rename the clusters")
	})

	t.Run("different workspaces suggests workspace_url", func(t *testing.T) {
		mockClient := new(MockT8cClient)
		mockClient.On("SearchEntityByName", mock.Anything).Return(build([]string{"t1", "t2"}, ids), nil).Once()

		_, err := findDatabricksSpec(mockClient, name, "", "")
		if !assert.Error(t, err) {
			return
		}
		assert.Contains(t, err.Error(), "set workspace_url to select one")
	})

	t.Run("cluster_id selects one cluster", func(t *testing.T) {
		mockClient := new(MockT8cClient)
		mockClient.On("SearchEntityByName", mock.Anything).Return(build([]string{"t1", "t1"}, ids), nil).Once()

		matches, err := findDatabricksSpec(mockClient, name, "", ids[1])
		assert.NoError(t, err)
		if assert.Len(t, matches, 1) {
			assert.Equal(t, "spec-1", matches[0].UUID)
		}
	})

	t.Run("unknown cluster_id matches nothing", func(t *testing.T) {
		mockClient := new(MockT8cClient)
		mockClient.On("SearchEntityByName", mock.Anything).Return(build([]string{"t1", "t1"}, ids), nil).Once()

		matches, err := findDatabricksSpec(mockClient, name, "", "0000-000000-unknown")
		assert.NoError(t, err)
		assert.Empty(t, matches)
	})
}
