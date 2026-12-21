// Copyright (c) IBM Corporation
// SPDX-License-Identifier: Apache-2.0

package provider

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"
	"github.com/IBM/turbonomic-go-client/api/generated"
	v2 "github.com/IBM/turbonomic-go-client/v2"
)

// Shared code for the turbonomic_entity and turbonomic_entities data sources.

// entityItemModel is a single entity, used as the turbonomic_entities list element.
type entityItemModel struct {
	ID              types.String `tfsdk:"id"`
	UUID            types.String `tfsdk:"uuid"`
	DisplayName     types.String `tfsdk:"display_name"`
	ClassName       types.String `tfsdk:"class_name"`
	State           types.String `tfsdk:"state"`
	EnvironmentType types.String `tfsdk:"environment_type"`
	Tags            types.Map    `tfsdk:"tags"`
	DiscoveredBy    types.String `tfsdk:"discovered_by"`
	CloudDetails    types.Object `tfsdk:"cloud_details"`
}

func entityCloudDetailsAttrTypes() map[string]attr.Type {
	return map[string]attr.Type{
		"provider":      types.StringType,
		"account_id":    types.StringType,
		"region":        types.StringType,
		"instance_type": types.StringType,
	}
}

func entityItemAttrTypes() map[string]attr.Type {
	return map[string]attr.Type{
		"id":               types.StringType,
		"uuid":             types.StringType,
		"display_name":     types.StringType,
		"class_name":       types.StringType,
		"state":            types.StringType,
		"environment_type": types.StringType,
		"tags":             types.MapType{ElemType: types.StringType},
		"discovered_by":    types.StringType,
		"cloud_details":    types.ObjectType{AttrTypes: entityCloudDetailsAttrTypes()},
	}
}

// entityComputedAttributes returns the read-only attributes of one entity.
func entityComputedAttributes() map[string]schema.Attribute {
	return map[string]schema.Attribute{
		"id": schema.StringAttribute{
			Description: "Identifier of the entity in Terraform state. Set to the entity UUID.",
			Computed:    true,
		},
		"uuid": schema.StringAttribute{
			Description: "The unique identifier (UUID) of the entity in Turbonomic.",
			Computed:    true,
		},
		"display_name": schema.StringAttribute{
			Description: "The display name of the entity.",
			Computed:    true,
		},
		"class_name": schema.StringAttribute{
			Description: "The entity type (for example VirtualMachine, Container, DatabaseServer).",
			Computed:    true,
		},
		"state": schema.StringAttribute{
			Description: "Operational state of the entity (for example ACTIVE, IDLE, SUSPENDED).",
			Computed:    true,
		},
		"environment_type": schema.StringAttribute{
			Description: "Environment classification of the entity. Values: CLOUD, ONPREM, HYBRID.",
			Computed:    true,
		},
		"tags": schema.MapAttribute{
			Description: "Tags discovered on or assigned to the entity. When a tag has multiple values they are joined with a comma.",
			Computed:    true,
			ElementType: types.StringType,
		},
		"discovered_by": schema.StringAttribute{
			Description: "Display name of the target that discovered the entity.",
			Computed:    true,
		},
		"cloud_details": schema.SingleNestedAttribute{
			Description: "Cloud placement details. Null for entities that are not cloud entities.",
			Computed:    true,
			Attributes: map[string]schema.Attribute{
				"provider": schema.StringAttribute{
					Description: "Cloud provider that owns the entity, derived from the discovering target type (AWS, AZURE or GCP).",
					Computed:    true,
				},
				"account_id": schema.StringAttribute{
					Description: "Turbonomic UUID of the cloud account or subscription (business account) that owns the entity.",
					Computed:    true,
				},
				"region": schema.StringAttribute{
					Description: "Region the entity is deployed in, as named by Turbonomic (for example aws-US East (Ohio)).",
					Computed:    true,
				},
				"instance_type": schema.StringAttribute{
					Description: "Instance, tier or template of the entity (for example m5.large), when applicable.",
					Computed:    true,
				},
			},
		},
	}
}

// entityDTO is the flattened view of a v2.Entity used by the entity data sources.
type entityDTO struct {
	UUID             string
	DisplayName      string
	ClassName        string
	EnvironmentType  string
	State            string
	DiscoveredByName string
	DiscoveredByType string
	TemplateName     string
	Tags             map[string][]string
	CloudAspect      *entityCloudAspect
}

// entityCloudAspect is the part of the cloud aspect exposed as cloud_details.
type entityCloudAspect struct {
	AccountUUID  string
	Region       string
	TemplateName string
}

func entityStr(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func newEntityDTO(e *v2.Entity) entityDTO {
	dto := entityDTO{
		UUID:        entityStr(e.Uuid),
		DisplayName: entityStr(e.DisplayName),
		ClassName:   entityStr(e.ClassName),
	}
	if e.EnvironmentType != nil {
		dto.EnvironmentType = string(*e.EnvironmentType)
	}
	if e.State != nil {
		dto.State = string(*e.State)
	}
	if e.DiscoveredBy != nil {
		dto.DiscoveredByName = entityStr(e.DiscoveredBy.DisplayName)
		dto.DiscoveredByType = e.DiscoveredBy.Type
	}
	if e.Template != nil {
		dto.TemplateName = entityStr(e.Template.DisplayName)
	}
	if e.Tags != nil {
		dto.Tags = *e.Tags
	}
	if ca := e.CloudAspect; ca != nil {
		dto.CloudAspect = &entityCloudAspect{}
		if ca.BusinessAccount != nil {
			dto.CloudAspect.AccountUUID = entityStr(ca.BusinessAccount.Uuid)
		}
		if ca.Region != nil {
			dto.CloudAspect.Region = entityStr(ca.Region.DisplayName)
		}
		if ca.Template != nil {
			dto.CloudAspect.TemplateName = entityStr(ca.Template.DisplayName)
		}
	}
	return dto
}

// configureEntityClient returns the v2 client from the provider data.
func configureEntityClient(req datasource.ConfigureRequest, diags *diag.Diagnostics) *v2.Client {
	if req.ProviderData == nil {
		return nil
	}

	data, ok := req.ProviderData.(*providerData)
	if !ok {
		diags.AddError(
			"unexpected data source configure type",
			fmt.Sprintf("expected *providerData, got: %T. please report this issue to the provider developers.", req.ProviderData),
		)
		return nil
	}

	// A nil client is not an error: Read warns and returns null.
	return data.V2Client
}

type entityAPI struct {
	client *v2.Client
}

// getByUUID reads one entity with its aspects.
func (a entityAPI) getByUUID(ctx context.Context, uuid string) (*entityDTO, error) {
	tflog.Debug(ctx, "reading entity", map[string]interface{}{"uuid": uuid})
	entity, err := a.client.Entities().Get(ctx, uuid, true)
	if err != nil {
		return nil, err
	}
	dto := newEntityDTO(entity)
	return &dto, nil
}

// search pages through GET /search and keeps exact display name and class
// matches, since the API's q parameter is a substring match. A limit above zero
// stops the search once that many matches are kept; truncated then reports
// whether more results may exist.
func (a entityAPI) search(ctx context.Context, displayName, className string, caseSensitive bool, limit int) ([]entityDTO, bool, error) {
	var matches []entityDTO
	var cursor *string
	seenCursors := map[string]struct{}{}
	for {
		params := &generated.GetSearchResultsParams{Cursor: cursor}
		if displayName != "" {
			params.Q = &displayName
		}
		if className != "" {
			params.Types = &[]string{className}
		}

		page, next, err := a.client.Entities().Search(ctx, params)
		if err != nil {
			return nil, false, err
		}
		tflog.Debug(ctx, "entity search page received", map[string]interface{}{
			"results":      len(page),
			"has_next":     next != nil,
			"total_kept":   len(matches),
			"display_name": displayName,
			"class_name":   className,
		})

		for i := range page {
			e := newEntityDTO(&page[i])
			if displayName != "" && !entityNameMatches(e.DisplayName, displayName, caseSensitive) {
				tflog.Trace(ctx, "search result dropped, display name is not an exact match", map[string]interface{}{
					"uuid": e.UUID, "display_name": e.DisplayName,
				})
				continue
			}
			if className != "" && !strings.EqualFold(e.ClassName, className) {
				tflog.Trace(ctx, "search result dropped, class does not match", map[string]interface{}{
					"uuid": e.UUID, "class_name": e.ClassName,
				})
				continue
			}
			// Search results can omit the cloud aspect; fetch the full entity.
			if strings.EqualFold(e.EnvironmentType, "CLOUD") && e.CloudAspect == nil && e.UUID != "" {
				tflog.Debug(ctx, "search result has no cloud aspect, fetching the full entity", map[string]interface{}{"uuid": e.UUID})
				full, err := a.getByUUID(ctx, e.UUID)
				switch {
				case err == nil && full.UUID == e.UUID:
					e = *full
				case err == nil:
					// The re-fetch returned a different entity; do not swap it in.
					tflog.Warn(ctx, "full entity does not match the search result, using the search result", map[string]interface{}{
						"uuid": e.UUID, "returned_uuid": full.UUID,
					})
				case isAuthEntityError(err):
					return nil, false, err
				default:
					// Keep the search result without cloud details.
					tflog.Warn(ctx, "could not fetch the full entity, using the search result", map[string]interface{}{
						"uuid": e.UUID, "error": err.Error(),
					})
				}
			}
			matches = append(matches, e)

			if limit > 0 && len(matches) >= limit {
				truncated := i < len(page)-1 || next != nil
				tflog.Debug(ctx, "entity search stopped at the limit", map[string]interface{}{
					"limit": limit, "matched": len(matches), "truncated": truncated,
				})
				return matches, truncated, nil
			}
		}

		// Stop when there is no next page or the server returns a cursor it
		// already gave us (a repeat or a longer cycle).
		if next == nil {
			tflog.Debug(ctx, "entity search complete", map[string]interface{}{"matched": len(matches)})
			return matches, false, nil
		}
		if _, seen := seenCursors[*next]; seen {
			tflog.Warn(ctx, "entity search returned a cursor that was already used, stopping pagination", map[string]interface{}{
				"cursor":  *next,
				"matched": len(matches),
			})
			return matches, false, nil
		}
		seenCursors[*next] = struct{}{}
		cursor = next
	}
}

func isAuthEntityError(err error) bool {
	return isEntityStatus(err, http.StatusUnauthorized) || isEntityStatus(err, http.StatusForbidden)
}

func isEntityStatus(err error, status int) bool {
	var apiErr *v2.APIError
	return errors.As(err, &apiErr) && apiErr.StatusCode == status
}

// addEntityAPIError adds err as a diagnostic: an error for 401/403, otherwise a
// warning. It returns true when an error was added and the caller must stop.
func addEntityAPIError(diags *diag.Diagnostics, action string, err error) bool {
	var apiErr *v2.APIError
	if errors.As(err, &apiErr) && (apiErr.StatusCode == http.StatusUnauthorized || apiErr.StatusCode == http.StatusForbidden) {
		diags.AddError(
			"permission denied",
			fmt.Sprintf("the provider credentials are not allowed to access this entity while %s. "+
				"the entity may be outside the scope of the configured user or oauth client.\n%s", action, err.Error()),
		)
		return true
	}
	diags.AddWarning("error while getting an entity", fmt.Sprintf("error %s: %s. returning null.", action, err.Error()))
	return false
}

func entityNameMatches(actual, wanted string, caseSensitive bool) bool {
	if caseSensitive {
		return actual == wanted
	}
	return strings.EqualFold(actual, wanted)
}

func describeEntityCriteria(uuid, displayName, className string) string {
	var parts []string
	if uuid != "" {
		parts = append(parts, fmt.Sprintf("uuid=%q", uuid))
	}
	if displayName != "" {
		parts = append(parts, fmt.Sprintf("display_name=%q", displayName))
	}
	if className != "" {
		parts = append(parts, fmt.Sprintf("class_name=%q", className))
	}
	return strings.Join(parts, ", ")
}

func summarizeEntityMatches(matches []entityDTO) string {
	const limit = 10
	parts := make([]string, 0, limit+1)
	for i, m := range matches {
		if i == limit {
			parts = append(parts, fmt.Sprintf("... and %d more", len(matches)-limit))
			break
		}
		parts = append(parts, fmt.Sprintf("%s (%s, uuid %s)", m.DisplayName, m.ClassName, m.UUID))
	}
	return strings.Join(parts, "; ")
}

func entityStringOrNull(s string) types.String {
	if s == "" {
		return types.StringNull()
	}
	return types.StringValue(s)
}

// entityCloudProvider maps a target type (e.g. "Azure Subscription") to AWS,
// AZURE or GCP, or "" when unknown.
func entityCloudProvider(targetType string) string {
	t := strings.ToLower(targetType)
	switch {
	case strings.Contains(t, "aws"):
		return "AWS"
	case strings.Contains(t, "azure"):
		return "AZURE"
	case strings.Contains(t, "gcp"), strings.Contains(t, "google"):
		return "GCP"
	}
	return ""
}

func buildEntityItemModel(ctx context.Context, e *entityDTO) (entityItemModel, diag.Diagnostics) {
	var diags diag.Diagnostics

	tagValues := make(map[string]string, len(e.Tags))
	keys := make([]string, 0, len(e.Tags))
	for k := range e.Tags {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		tagValues[k] = strings.Join(e.Tags[k], ",")
	}
	tags, d := types.MapValueFrom(ctx, types.StringType, tagValues)
	diags.Append(d...)

	cloudDetails := types.ObjectNull(entityCloudDetailsAttrTypes())
	if ca := e.CloudAspect; ca != nil || strings.EqualFold(e.EnvironmentType, "CLOUD") {
		var account, region, instanceType string
		if ca != nil {
			account = ca.AccountUUID
			region = ca.Region
			instanceType = ca.TemplateName
		}
		if instanceType == "" {
			instanceType = e.TemplateName
		}
		cloudDetails, d = types.ObjectValue(entityCloudDetailsAttrTypes(), map[string]attr.Value{
			"provider":      entityStringOrNull(entityCloudProvider(e.DiscoveredByType)),
			"account_id":    entityStringOrNull(account),
			"region":        entityStringOrNull(region),
			"instance_type": entityStringOrNull(instanceType),
		})
		diags.Append(d...)
	}

	return entityItemModel{
		ID:              entityStringOrNull(e.UUID),
		UUID:            entityStringOrNull(e.UUID),
		DisplayName:     entityStringOrNull(e.DisplayName),
		ClassName:       entityStringOrNull(e.ClassName),
		State:           entityStringOrNull(e.State),
		EnvironmentType: entityStringOrNull(e.EnvironmentType),
		Tags:            tags,
		DiscoveredBy:    entityStringOrNull(e.DiscoveredByName),
		CloudDetails:    cloudDetails,
	}, diags
}
