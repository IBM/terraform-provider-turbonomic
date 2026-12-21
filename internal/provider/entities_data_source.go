// Copyright (c) IBM Corporation
// SPDX-License-Identifier: Apache-2.0

package provider

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/datasource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"
	v2 "github.com/IBM/turbonomic-go-client/v2"
)

var _ datasource.DataSource = &entitiesDataSource{}
var _ datasource.DataSourceWithConfigure = &entitiesDataSource{}

// defaultEntitiesReadTimeout bounds one read when the timeouts block sets no read value.
const defaultEntitiesReadTimeout = 10 * time.Minute

func NewEntitiesDataSource() datasource.DataSource {
	return &entitiesDataSource{}
}

type entitiesDataSource struct {
	client *v2.Client
}

type entitiesDataSourceModel struct {
	DisplayName   types.String   `tfsdk:"display_name"`
	ClassName     types.String   `tfsdk:"class_name"`
	CaseSensitive types.Bool     `tfsdk:"case_sensitive"`
	Limit         types.Int64    `tfsdk:"limit"`
	Entities      types.List     `tfsdk:"entities"`
	Timeouts      timeouts.Value `tfsdk:"timeouts"`
}

func (d *entitiesDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_entities"
}

func (d *entitiesDataSource) Schema(ctx context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Lists the Turbonomic entities of a given entity type, optionally filtered by display name, with the " +
			"metadata of each (UUID, class, state, tags, discovering target and cloud details). " +
			"Use turbonomic_entity to look up exactly one entity.",
		Attributes: map[string]schema.Attribute{
			"display_name": schema.StringAttribute{
				Description: "The display name to match exactly. Narrows the entities of class_name.",
				Optional:    true,
				Validators: []validator.String{
					stringvalidator.LengthAtLeast(1),
				},
			},
			"class_name": schema.StringAttribute{
				Description: "The entity type to match (for example VirtualMachine, Container, ContainerPod, DatabaseServer, " +
					"Storage, BusinessApplication; see Entity types for the full list). Required, because the Turbonomic search API needs an entity type.",
				Required: true,
				Validators: []validator.String{
					stringvalidator.LengthAtLeast(1),
				},
			},
			"case_sensitive": schema.BoolAttribute{
				Description: "Whether display_name matching is case-sensitive. Defaults to true.",
				Optional:    true,
				Computed:    true,
			},
			"limit": schema.Int64Attribute{
				Description: "The maximum number of entities to return. The search stops once this many matches are found, " +
					"and a warning is shown when more may exist. When unset, all matching entities are returned. " +
					"Set it when class_name is broad, to bound the memory, state size and API calls of the read.",
				Optional: true,
				Validators: []validator.Int64{
					int64validator.AtLeast(1),
				},
			},
			"timeouts": timeouts.Attributes(ctx),
			"entities": schema.ListNestedAttribute{
				Description: "The matching entities. Empty when nothing matches.",
				Computed:    true,
				NestedObject: schema.NestedAttributeObject{
					Attributes: entityComputedAttributes(),
				},
			},
		},
	}
}

func (d *entitiesDataSource) Configure(ctx context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	if client := configureEntityClient(req, &resp.Diagnostics); client != nil {
		d.client = client
	}
	if resp.Diagnostics.HasError() {
		tflog.Error(ctx, "failed to configure entities data source")
		return
	}
}

func (d *entitiesDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var config entitiesDataSourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		tflog.Error(ctx, "failed to get config for entities data source")
		return
	}

	displayName := config.DisplayName.ValueString()
	className := config.ClassName.ValueString()
	caseSensitive := config.CaseSensitive.IsNull() || config.CaseSensitive.ValueBool()
	limit := int(config.Limit.ValueInt64())

	readTimeout, diags := config.Timeouts.Read(ctx, defaultEntitiesReadTimeout)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		tflog.Error(ctx, "failed to read timeouts for entities data source")
		return
	}
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()

	tflog.Debug(ctx, "reading entities data source", map[string]interface{}{
		"display_name":   displayName,
		"class_name":     className,
		"case_sensitive": caseSensitive,
		"limit":          limit,
		"read_timeout":   readTimeout.String(),
	})

	emptyState := entitiesDataSourceModel{
		DisplayName:   config.DisplayName,
		ClassName:     config.ClassName,
		CaseSensitive: types.BoolValue(caseSensitive),
		Limit:         config.Limit,
		Entities:      types.ListValueMust(types.ObjectType{AttrTypes: entityItemAttrTypes()}, []attr.Value{}),
		Timeouts:      config.Timeouts,
	}

	if d.client == nil {
		tflog.Warn(ctx, "turbonomic client is not configured, returning an empty list")
		resp.Diagnostics.AddWarning("error while getting entities", "turbonomic client is not configured. returning an empty list.")
		resp.Diagnostics.Append(resp.State.Set(ctx, &emptyState)...)
		return
	}

	matches, truncated, err := entityAPI{client: d.client}.search(ctx, displayName, className, caseSensitive, limit)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			resp.Diagnostics.AddError(
				"timed out while searching entities",
				fmt.Sprintf("the search did not finish within the read timeout of %s. "+
					"narrow the search with display_name, set limit, or raise timeouts.read.", readTimeout),
			)
			return
		}
		if !addEntityAPIError(&resp.Diagnostics, "searching entities", err) {
			resp.Diagnostics.Append(resp.State.Set(ctx, &emptyState)...)
		}
		return
	}

	items := make([]attr.Value, 0, len(matches))
	for i := range matches {
		model, diags := buildEntityItemModel(ctx, &matches[i])
		resp.Diagnostics.Append(diags...)
		if resp.Diagnostics.HasError() {
			tflog.Error(ctx, "failed to build entity item model")
			return
		}
		obj, diags := types.ObjectValueFrom(ctx, entityItemAttrTypes(), model)
		resp.Diagnostics.Append(diags...)
		if resp.Diagnostics.HasError() {
			tflog.Error(ctx, "failed to convert entity item model to object value")
			return
		}
		items = append(items, obj)
	}

	entities, diags := types.ListValue(types.ObjectType{AttrTypes: entityItemAttrTypes()}, items)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		tflog.Error(ctx, "failed to create entities list value")
		return
	}

	if truncated {
		resp.Diagnostics.AddWarning(
			"entities truncated by limit",
			fmt.Sprintf("the search stopped after %d entities because of limit; more matching entities may exist.", limit),
		)
	}

	tflog.Debug(ctx, "entities data source read complete", map[string]interface{}{"matched": len(matches), "truncated": truncated})

	resp.Diagnostics.Append(resp.State.Set(ctx, &entitiesDataSourceModel{
		DisplayName:   config.DisplayName,
		ClassName:     config.ClassName,
		CaseSensitive: types.BoolValue(caseSensitive),
		Limit:         config.Limit,
		Entities:      entities,
		Timeouts:      config.Timeouts,
	})...)
}
