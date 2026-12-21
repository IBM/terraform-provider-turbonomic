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
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"
	turboclient "github.com/IBM/turbonomic-go-client"
	v2 "github.com/IBM/turbonomic-go-client/v2"
)

var (
	_ datasource.DataSource              = &databricksClusterDataSource{}
	_ datasource.DataSourceWithConfigure = &databricksClusterDataSource{}
)

type DatabricksClusterEntityModel struct {
	// Input fields
	WorkspaceURL      types.String `tfsdk:"workspace_url"`
	ClusterID         types.String `tfsdk:"cluster_id"`
	ClusterName       types.String `tfsdk:"cluster_name"`
	DefaultDriverType types.String `tfsdk:"default_driver_type"`

	// Entities
	DriverEntityUUID  types.String `tfsdk:"driver_entity_uuid"`
	WorkersEntityUUID types.String `tfsdk:"workers_entity_uuid"`

	// Current (live) settings
	CurrentDriverType types.String `tfsdk:"current_driver_type"`
	CurrentNodeType   types.String `tfsdk:"current_node_type"`
	CurrentMinWorkers types.Int64  `tfsdk:"current_min_workers"`
	CurrentMaxWorkers types.Int64  `tfsdk:"current_max_workers"`

	// New (recommended) settings
	NewDriverType types.String `tfsdk:"new_driver_type"`
	NewNodeType   types.String `tfsdk:"new_node_type"`
	NewMinWorkers types.Int64  `tfsdk:"new_min_workers"`
	NewMaxWorkers types.Int64  `tfsdk:"new_max_workers"`
}

type databricksClusterDataSource struct {
	client   *turboclient.Client
	v2Client *v2.Client
}

func NewDatabricksClusterDataSource() datasource.DataSource {
	return &databricksClusterDataSource{}
}

func (d *databricksClusterDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_databricks_cluster"
}

func (d *databricksClusterDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Retrieves Turbonomic optimization recommendations for an Azure Databricks cluster. " +
			"Returns the recommended driver and worker node types and worker counts derived from the SCALE actions " +
			"on the cluster's driver and worker virtual machine specs. " +
			"When Turbonomic has no active recommendation, the current settings of the cluster are returned.",
		Attributes: map[string]schema.Attribute{
			"workspace_url": schema.StringAttribute{
				MarkdownDescription: "URL of the Azure Databricks workspace that contains the cluster, " +
					"Optional: when omitted, the cluster is looked up by name in all Databricks workspace targets " +
					"of Turbonomic and this attribute is set to the URL of the workspace where it was found. " +
					"Set it when the same cluster name exists in more than one workspace.",
				Optional: true,
				Computed: true,
				Validators: []validator.String{
					stringvalidator.LengthAtLeast(1),
				},
			},
			"cluster_name": schema.StringAttribute{
				MarkdownDescription: "Name of the Databricks cluster as it appears in Turbonomic.",
				Required:            true,
				Validators: []validator.String{
					stringvalidator.LengthAtLeast(1),
				},
			},
			"cluster_id": schema.StringAttribute{
				MarkdownDescription: "ID of the Databricks cluster, for example `0518-055426-2t3btlma`. " +
					"Optional: set it when several clusters in the same workspace share the same `cluster_name`; " +
					"it is matched against the cluster ID contained in the vendor ID of the cluster's entities in Turbonomic.",
				Optional: true,
				Validators: []validator.String{
					stringvalidator.LengthAtLeast(1),
				},
			},
			"default_driver_type": schema.StringAttribute{
				MarkdownDescription: "Azure VM size of the driver node to use when Turbonomic has no data for the cluster " +
					"(no matching cluster, or no current and no recommended driver type), for example `Standard_DS4_v2`. " +
					"Used as the last fallback of `current_driver_type` and `new_driver_type`.",
				Optional: true,
				Validators: []validator.String{
					stringvalidator.LengthAtLeast(1),
				},
			},

			// ── Output: entities ───────────────────────────────────────────────
			"driver_entity_uuid": schema.StringAttribute{
				MarkdownDescription: "Turbonomic UUID of the driver (or single node) virtual machine spec of the cluster.",
				Computed:            true,
			},
			"workers_entity_uuid": schema.StringAttribute{
				MarkdownDescription: "Turbonomic UUID of the workers virtual machine spec of the cluster. Empty for single node clusters.",
				Computed:            true,
			},

			// ── Output: current settings ───────────────────────────────────────
			"current_driver_type": schema.StringAttribute{
				MarkdownDescription: "Current Azure VM size of the driver node, for example `Standard_DS4_v2`.",
				Computed:            true,
			},
			"current_node_type": schema.StringAttribute{
				MarkdownDescription: "Current Azure VM size of the worker nodes. For single node clusters this is the driver node size.",
				Computed:            true,
			},
			"current_min_workers": schema.Int64Attribute{
				MarkdownDescription: "Current minimum number of workers. Equals `current_max_workers` when autoscaling is disabled.",
				Computed:            true,
			},
			"current_max_workers": schema.Int64Attribute{
				MarkdownDescription: "Current maximum number of workers. Equals `current_min_workers` when autoscaling is disabled.",
				Computed:            true,
			},

			// ── Output: recommendation ─────────────────────────────────────────
			"new_driver_type": schema.StringAttribute{
				MarkdownDescription: "Azure VM size Turbonomic recommends for the driver node. Falls back to `current_driver_type`, then to `default_driver_type`.",
				Computed:            true,
			},
			"new_node_type": schema.StringAttribute{
				MarkdownDescription: "Azure VM size Turbonomic recommends for the worker nodes. Falls back to `current_node_type`.",
				Computed:            true,
			},
			"new_min_workers": schema.Int64Attribute{
				MarkdownDescription: "Minimum number of workers Turbonomic recommends. Falls back to `current_min_workers`.",
				Computed:            true,
			},
			"new_max_workers": schema.Int64Attribute{
				MarkdownDescription: "Maximum number of workers Turbonomic recommends. Falls back to `current_max_workers`.",
				Computed:            true,
			},
		},
	}
}

func (d *databricksClusterDataSource) Configure(ctx context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	data, ok := req.ProviderData.(*providerData)
	if !ok {
		resp.Diagnostics.AddError(
			"unexpected data-source configure type",
			fmt.Sprintf("expected: *providerData, got: %T. please report this issue to the provider developers.", req.ProviderData),
		)
		return
	}
	var clientOk bool
	d.client, clientOk = data.Client.(*turboclient.Client)
	if !clientOk {
		tflog.Debug(ctx, fmt.Sprintf("databricks cluster data source: provider client is not a *turboclient.Client, got %T", data.Client))
	}
	d.v2Client = data.V2Client
}

func (d *databricksClusterDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var state DatabricksClusterEntityModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	if d.client == nil {
		setDatabricksClusterDefaults(&state)
		resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
		return
	}

	cluster := state.ClusterName.ValueString()
	workspaceURL := state.WorkspaceURL.ValueString()
	clusterID := state.ClusterID.ValueString()

	var driverSpecs, workerSpecs turboclient.SearchResults
	var targetUUID string
	var err error
	if workspaceURL != "" {
		targetUUID, err = findDatabricksWorkspaceTarget(ctx, d.v2Client, workspaceURL)
	}
	if err == nil {
		driverSpecs, err = findDatabricksSpec(d.client, cluster+databricksDriverSuffix, targetUUID, clusterID)
	}
	if err == nil && len(driverSpecs) == 0 {
		driverSpecs, err = findDatabricksSpec(d.client, cluster+databricksSingleNodeSuffix, targetUUID, clusterID)
	}
	if err == nil && len(driverSpecs) > 0 {
		// the workers belong to the workspace target that discovered the driver
		workerSpecs, err = findDatabricksSpec(d.client, cluster+databricksWorkersSuffix, driverSpecs[0].DiscoveredBy.UUID, clusterID)
	}
	if err == nil && len(driverSpecs) == 0 {
		err = fmt.Errorf("no databricks cluster %q found (workspace_url %q)", cluster, workspaceURL)
	}

	if err != nil {
		tflog.Warn(ctx, err.Error())
		resp.Diagnostics.AddWarning("error while getting databricks cluster entities", err.Error())
		setDatabricksClusterDefaults(&state)
		resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
		return
	}

	driver := driverSpecs[0]
	if workspaceURL == "" {
		url, urlErr := getDatabricksWorkspaceURL(ctx, d.v2Client, driver.DiscoveredBy.UUID)
		if urlErr != nil {
			tflog.Warn(ctx, urlErr.Error())
		} else {
			state.WorkspaceURL = types.StringValue(url)
		}
	}
	driverAspect := driver.Aspects.VirtualMachineSpecAspect
	state.DriverEntityUUID = types.StringValue(driver.UUID)
	state.CurrentDriverType = types.StringValue(databricksInstanceType(driverAspect.InstanceTemplateInstanceType, driverAspect.CloudTierIds))

	// A single node cluster has no workers spec: workers are always 0 and the node type is the driver type.
	state.CurrentNodeType = state.CurrentDriverType
	state.CurrentMinWorkers = types.Int64Value(0)
	state.CurrentMaxWorkers = types.Int64Value(0)
	state.WorkersEntityUUID = types.StringValue("")

	if len(workerSpecs) > 0 {
		workers := workerSpecs[0]
		workersAspect := workers.Aspects.VirtualMachineSpecAspect
		state.WorkersEntityUUID = types.StringValue(workers.UUID)
		state.CurrentNodeType = types.StringValue(databricksInstanceType(workersAspect.InstanceTemplateInstanceType, workersAspect.CloudTierIds))
		if workersAspect.MinSize != nil {
			state.CurrentMinWorkers = types.Int64Value(int64(*workersAspect.MinSize))
		}
		if workersAspect.MaxSize != nil {
			state.CurrentMaxWorkers = types.Int64Value(int64(*workersAspect.MaxSize))
		}
	}
	tflog.Debug(ctx, fmt.Sprintf("databricks cluster %q found in workspace %q: driver spec %s, workers spec %s",
		cluster, workspaceURL, state.DriverEntityUUID.ValueString(), state.WorkersEntityUUID.ValueString()))

	// ── 2. Pending SCALE actions of the driver and workers ───────────────────
	driverRec := d.specRecommendation(ctx, driver.UUID, state.CurrentDriverType.ValueString())
	if driverRec.InstanceType != "" {
		state.NewDriverType = types.StringValue(driverRec.InstanceType)
	}

	if len(workerSpecs) > 0 {
		workersRec := d.specRecommendation(ctx, workerSpecs[0].UUID, state.CurrentNodeType.ValueString())
		if workersRec.InstanceType != "" {
			state.NewNodeType = types.StringValue(workersRec.InstanceType)
		}
		if workersRec.CountDelta != 0 {
			state.NewMinWorkers = types.Int64Value(shiftWorkerCount(state.CurrentMinWorkers.ValueInt64(), workersRec.CountDelta))
			state.NewMaxWorkers = types.Int64Value(shiftWorkerCount(state.CurrentMaxWorkers.ValueInt64(), workersRec.CountDelta))
		}
	} else if driverRec.InstanceType != "" {
		// single node cluster: the driver is the only node
		state.NewNodeType = state.NewDriverType
	}

	// ── 3. Fallback to the current settings ──────────────────────────────────
	setDatabricksClusterDefaults(&state)

	if err := TagEntity(d.client, driver.UUID); err != nil {
		resp.Diagnostics.AddWarning("error while tagging an entity", err.Error())
	}
	if len(workerSpecs) > 0 {
		if err := TagEntity(d.client, workerSpecs[0].UUID); err != nil {
			resp.Diagnostics.AddWarning("error while tagging an entity", err.Error())
		}
	}

	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

// specRecommendation returns the recommendation of the pending SCALE actions of a VM spec.
// Errors while reading actions are reported as a warning in the log and treated as no recommendation.
func (d *databricksClusterDataSource) specRecommendation(ctx context.Context, uuid, currentType string) databricksSpecRecommendation {
	actions, err := getReadyScaleActions(ctx, d.v2Client, uuid)
	if err != nil {
		tflog.Warn(ctx, fmt.Sprintf("error getting actions for databricks spec %s: %s", uuid, err))
		return databricksSpecRecommendation{}
	}
	tflog.Debug(ctx, fmt.Sprintf("databricks spec %s has %d pending scale action(s)", uuid, len(actions)))
	return databricksRecommendation(actions, currentType)
}

// setDatabricksClusterDefaults applies the fallback chain: new value, then current value, then
// (for the driver type) the default driver type entered by the user.
// Attributes that Turbonomic could not provide are left null.
func setDatabricksClusterDefaults(state *DatabricksClusterEntityModel) {
	state.CurrentDriverType = applyDefaultIfEmptyGeneric(state.CurrentDriverType, state.DefaultDriverType)
	state.NewDriverType = applyDefaultIfEmptyGeneric(state.NewDriverType, state.CurrentDriverType)
	state.NewNodeType = applyDefaultIfEmptyGeneric(state.NewNodeType, state.CurrentNodeType)
	state.NewMinWorkers = applyDefaultIfEmptyGeneric(state.NewMinWorkers, state.CurrentMinWorkers)
	state.NewMaxWorkers = applyDefaultIfEmptyGeneric(state.NewMaxWorkers, state.CurrentMaxWorkers)
}

// databricksInstanceType returns the instance type of a VM spec, preferring the instance template type.
func databricksInstanceType(templateType, cloudTierIDs string) string {
	if templateType != "" {
		return templateType
	}
	return cloudTierIDs
}
