// Copyright (c) IBM Corporation
// SPDX-License-Identifier: Apache-2.0

package provider

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"
	v2 "github.com/IBM/turbonomic-go-client/v2"
)

var _ datasource.DataSource = &entityDataSource{}
var _ datasource.DataSourceWithConfigure = &entityDataSource{}

func NewEntityDataSource() datasource.DataSource {
	return &entityDataSource{}
}

type entityDataSource struct {
	client *v2.Client
}

type entityDataSourceModel struct {
	ID              types.String `tfsdk:"id"`
	UUID            types.String `tfsdk:"uuid"`
	DisplayName     types.String `tfsdk:"display_name"`
	ClassName       types.String `tfsdk:"class_name"`
	CaseSensitive   types.Bool   `tfsdk:"case_sensitive"`
	State           types.String `tfsdk:"state"`
	EnvironmentType types.String `tfsdk:"environment_type"`
	Tags            types.Map    `tfsdk:"tags"`
	DiscoveredBy    types.String `tfsdk:"discovered_by"`
	CloudDetails    types.Object `tfsdk:"cloud_details"`
}

func (d *entityDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_entity"
}

func (d *entityDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	attributes := entityComputedAttributes()

	attributes["uuid"] = schema.StringAttribute{
		Description: "The unique identifier (UUID) of the entity. Looks the entity up directly. " +
			"When display_name or class_name is also set, the entity must match them, otherwise it is reported as not found. " +
			"At least one of uuid, display_name or class_name must be set.",
		Optional: true,
		Computed: true,
		Validators: []validator.String{
			stringvalidator.LengthAtLeast(1),
			stringvalidator.AtLeastOneOf(path.MatchRoot("display_name"), path.MatchRoot("class_name")),
		},
	}
	attributes["display_name"] = schema.StringAttribute{
		Description: "The display name of the entity to match exactly. Requires class_name, because the " +
			"Turbonomic search API needs an entity type.",
		Optional: true,
		Computed: true,
		Validators: []validator.String{
			stringvalidator.LengthAtLeast(1),
			stringvalidator.AlsoRequires(path.MatchRoot("class_name")),
		},
	}
	attributes["class_name"] = schema.StringAttribute{
		Description: "The entity type to match (for example VirtualMachine, Container, ContainerPod, DatabaseServer, " +
			"Storage, BusinessApplication; see Entity types for the full list). Required when display_name is set. If it alone matches several " +
			"entities, also set display_name.",
		Optional: true,
		Computed: true,
		Validators: []validator.String{
			stringvalidator.LengthAtLeast(1),
		},
	}
	attributes["case_sensitive"] = schema.BoolAttribute{
		Description: "Whether display_name matching is case-sensitive. Defaults to true.",
		Optional:    true,
		Computed:    true,
	}

	resp.Schema = schema.Schema{
		Description: "Looks up a single Turbonomic entity by UUID, or by display name and entity type, and exposes its " +
			"metadata (UUID, class, state, tags, discovering target and cloud details). When the criteria match more than " +
			"one entity the data source returns a warning and null attributes. Use turbonomic_entities to read several entities.",
		Attributes: attributes,
	}
}

func (d *entityDataSource) Configure(ctx context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	if client := configureEntityClient(req, &resp.Diagnostics); client != nil {
		d.client = client
	}
	if resp.Diagnostics.HasError() {
		tflog.Error(ctx, "failed to configure entity data source")
		return
	}
}

func (d *entityDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var config entityDataSourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		tflog.Error(ctx, "failed to get config for entity data source")
		return
	}

	uuid := config.UUID.ValueString()
	displayName := config.DisplayName.ValueString()
	className := config.ClassName.ValueString()
	caseSensitive := config.CaseSensitive.IsNull() || config.CaseSensitive.ValueBool()

	tflog.Debug(ctx, "reading entity data source", map[string]interface{}{
		"uuid":           uuid,
		"display_name":   displayName,
		"class_name":     className,
		"case_sensitive": caseSensitive,
	})

	// Computed attributes stay null unless exactly one entity is resolved.
	state := entityDataSourceModel{
		ID:              types.StringNull(),
		UUID:            config.UUID,
		DisplayName:     config.DisplayName,
		ClassName:       config.ClassName,
		CaseSensitive:   types.BoolValue(caseSensitive),
		State:           types.StringNull(),
		EnvironmentType: types.StringNull(),
		Tags:            types.MapNull(types.StringType),
		DiscoveredBy:    types.StringNull(),
		CloudDetails:    types.ObjectNull(entityCloudDetailsAttrTypes()),
	}

	if d.client == nil {
		tflog.Warn(ctx, "turbonomic client is not configured, returning null")
		resp.Diagnostics.AddWarning("error while getting an entity", "turbonomic client is not configured. all attributes are null.")
		resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
		return
	}

	api := entityAPI{client: d.client}

	var matches []entityDTO
	if uuid != "" {
		tflog.Debug(ctx, "looking up entity by uuid", map[string]interface{}{"uuid": uuid})
		entity, err := api.getByUUID(ctx, uuid)
		switch {
		case err == nil:
			classMatches := className == "" || strings.EqualFold(entity.ClassName, className)
			nameMatches := displayName == "" || entity.DisplayName == displayName ||
				(!caseSensitive && strings.EqualFold(entity.DisplayName, displayName))
			if classMatches && nameMatches {
				matches = append(matches, *entity)
			} else {
				tflog.Debug(ctx, "entity found by uuid does not match the other criteria", map[string]interface{}{
					"uuid":            uuid,
					"requested_class": className,
					"actual_class":    entity.ClassName,
					"requested_name":  displayName,
					"actual_name":     entity.DisplayName,
					"case_sensitive":  caseSensitive,
				})
			}
		case isEntityStatus(err, http.StatusNotFound):
			tflog.Debug(ctx, "no entity found for uuid", map[string]interface{}{"uuid": uuid})
			// Leave matches empty; reported as not found below.
		default:
			if !addEntityAPIError(&resp.Diagnostics, "reading entity "+uuid, err) {
				// Non-auth failure: warn and return null.
				resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
			}
			return
		}
	} else {
		tflog.Debug(ctx, "searching entities by name and class")
		var err error
		matches, _, err = api.search(ctx, displayName, className, caseSensitive, 0)
		if err != nil {
			if !addEntityAPIError(&resp.Diagnostics, "searching entities", err) {
				// Non-auth failure: warn and return null.
				resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
			}
			return
		}
	}

	criteria := describeEntityCriteria(uuid, displayName, className)
	tflog.Debug(ctx, "entity lookup finished", map[string]interface{}{
		"criteria": criteria,
		"matched":  len(matches),
	})

	if len(matches) == 0 {
		tflog.Warn(ctx, "entity with matching criteria not found, returning null", map[string]interface{}{"criteria": criteria})
		resp.Diagnostics.AddWarning(
			"entity with matching criteria not found",
			"no entity matches "+criteria+". all attributes are null.",
		)
		resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
		return
	}

	if len(matches) > 1 {
		tflog.Warn(ctx, "multiple entities match, returning null", map[string]interface{}{
			"criteria": criteria,
			"matched":  len(matches),
		})
		resp.Diagnostics.AddWarning(
			"multiple entities match, returning null",
			ambiguousEntityDetail(len(matches), criteria, displayName, className, matches),
		)
		resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
		return
	}

	m, diags := buildEntityItemModel(ctx, &matches[0])
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		tflog.Error(ctx, "failed to build entity model")
		return
	}

	state.ID = m.UUID
	state.State = m.State
	state.EnvironmentType = m.EnvironmentType
	state.Tags = m.Tags
	state.DiscoveredBy = m.DiscoveredBy
	state.CloudDetails = m.CloudDetails
	if state.UUID.IsNull() {
		state.UUID = m.UUID
	}
	if state.DisplayName.IsNull() {
		state.DisplayName = m.DisplayName
	}
	if state.ClassName.IsNull() {
		state.ClassName = m.ClassName
	}

	tflog.Debug(ctx, "entity found", map[string]interface{}{
		"uuid":         m.UUID.ValueString(),
		"display_name": m.DisplayName.ValueString(),
		"class_name":   m.ClassName.ValueString(),
	})

	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

// ambiguousEntityDetail suggests the next input to narrow the match: the missing
// display_name or class_name first, then uuid.
func ambiguousEntityDetail(count int, criteria, displayName, className string, matches []entityDTO) string {
	var next string
	switch {
	case displayName != "" && className == "":
		next = "set class_name as well to narrow the search. if that still matches several entities, set uuid."
	case className != "" && displayName == "":
		next = "set display_name as well to narrow the search. if that still matches several entities, set uuid."
	default:
		next = "set uuid to select a single entity."
	}
	return fmt.Sprintf("%d entities match %s. %s all attributes are null until the criteria identify one entity.\nmatches: %s",
		count, criteria, next, summarizeEntityMatches(matches))
}
