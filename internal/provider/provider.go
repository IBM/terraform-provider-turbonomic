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
	"os"

	turboclient "github.com/IBM/turbonomic-go-client"
	"github.com/IBM/turbonomic-go-client/api/generated"
	turboLogging "github.com/IBM/turbonomic-go-client/logging"
	v2 "github.com/IBM/turbonomic-go-client/v2"

	"github.com/hashicorp/go-hclog"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/function"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/provider/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"

	"github.com/IBM/terraform-provider-turbonomic/pkg/logger"
)

var (
	_ provider.Provider              = &turbonomicProvider{}
	_ provider.ProviderWithFunctions = &turbonomicProvider{}
)

// providerData contains both v1 and v2 clients.
type providerData struct {
	Client   turboclient.T8cClient
	V2Client *v2.Client
}

type turbonomicProvider struct {
	version  string
	typeName string
}

type turbonomicProviderModel struct {
	Hostname     types.String `tfsdk:"hostname"`
	Username     types.String `tfsdk:"username"`
	Password     types.String `tfsdk:"password"`
	ClientId     types.String `tfsdk:"client_id"`
	ClientSecret types.String `tfsdk:"client_secret"`
	Role         types.String `tfsdk:"role"`
	Skipverify   types.Bool   `tfsdk:"skipverify"`
}

func (p *turbonomicProvider) Metadata(ctx context.Context, req provider.MetadataRequest, resp *provider.MetadataResponse) {
	resp.TypeName = p.typeName
	resp.Version = p.version
}

func (p *turbonomicProvider) Schema(ctx context.Context, req provider.SchemaRequest, resp *provider.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Interact with a Turbonomic instance.",
		Attributes: map[string]schema.Attribute{
			"hostname": schema.StringAttribute{
				MarkdownDescription: "hostname or IP Address of Turbonomic Instance; " +
					"use TURBO_HOSTNAME to set with an environment variable",
				Description: "hostname or IP Address of Turbonomic Instance; " +
					"use TURBO_HOSTNAME to set with an environment variable",
				Optional: true,
			},
			"username": schema.StringAttribute{
				MarkdownDescription: "username to access the Turbonomic Instance; " +
					"use TURBO_USERNAME to set with an environment variable",
				Description: "username to access the Turbonomic Instance; " +
					"use TURBO_USERNAME to set with an environment variable",
				Optional: true,
			},
			"password": schema.StringAttribute{
				MarkdownDescription: "password for the username to access the Turbonomic Instance; " +
					"use TURBO_PASSWORD to set with an environment variable",
				Description: "password for the username to access the Turbonomic Instance; " +
					"use TURBO_PASSWORD to set with an environment variable",
				Optional:  true,
				Sensitive: true,
			},
			"client_id": schema.StringAttribute{
				MarkdownDescription: "the OAuth 2.0 client ID that can be used to access the Turbonomic " +
					"instance; use TURBO_CLIENT_ID to set with an environment variable",
				Description: "the OAuth 2.0 client ID that can be used to access the Turbonomic " +
					"instance; use TURBO_CLIENT_ID to set with an environment variable",
				Optional: true,
			},
			"client_secret": schema.StringAttribute{
				MarkdownDescription: "the OAuth 2.0 client secret that can be used to access the Turbonomic " +
					"instance; use TURBO_CLIENT_SECRET to set with an environment variable",
				Description: "the OAuth 2.0 client secret that can be used to access the Turbonomic " +
					"instance; use TURBO_CLIENT_SECRET to set with an environment variable",
				Optional:  true,
				Sensitive: true,
			},
			"role": schema.StringAttribute{
				MarkdownDescription: "the OAuth 2.0 role that can be used to access the Turbonomic " +
					"instance; use TURBO_ROLE to set with an environment variable",
				Description: "the OAuth 2.0 role that can be used to access the Turbonomic " +
					"instance; use TURBO_ROLE to set with an environment variable",
				Optional: true,
			},
			"skipverify": schema.BoolAttribute{
				MarkdownDescription: "boolean on whether to verify the SSL or TLS certificate for the hostname",
				Description:         "boolean on whether to verify the SSL or TLS certificate for the hostname",
				Optional:            true,
			},
		},
	}
}

func (p *turbonomicProvider) Configure(ctx context.Context, req provider.ConfigureRequest, resp *provider.ConfigureResponse) {
	tflog.Info(ctx, "configuring turbonomic client")

	var config turbonomicProviderModel
	diags := req.Config.Get(ctx, &config)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	if config.Hostname.IsUnknown() {
		resp.Diagnostics.AddAttributeError(
			path.Root("hostname"),
			"unknown turbonomic api hostname",
			"the provider cannot create the turbonomic api client; unknown configuration value for the turbonomic api hostname. "+
				"either target apply the source of the value first, set the value statically in the configuration, or use the TURBO_HOSTNAME environment variable.",
		)
	}

	if config.Username.IsUnknown() {
		resp.Diagnostics.AddAttributeError(
			path.Root("username"),
			"unknown turbonomic api username",
			"the provider cannot create the turbonomic api client; unknown configuration value for the turbonomic api username. "+
				"either target apply the source of the value first, set the value statically in the configuration, or use the TURBO_USERNAME environment variable.",
		)
	}

	if config.Password.IsUnknown() {
		resp.Diagnostics.AddAttributeError(
			path.Root("password"),
			"unknown turbonomic api password",
			"the provider cannot create the turbonomic api client; unknown configuration value for the turbonomic api password. "+
				"either target apply the source of the value first, set the value statically in the configuration, or use the TURBO_PASSWORD environment variable.",
		)
	}

	if config.ClientId.IsUnknown() {
		resp.Diagnostics.AddAttributeError(
			path.Root("client_id"),
			"unknown turbonomic api client_id",
			"the provider cannot create the turbonomic api client; unknown configuration value for the turbonomic api client_id. "+
				"either target apply the source of the value first, set the value statically in the configuration, or use the TURBO_CLIENT_ID environment variable.",
		)
	}

	if config.ClientSecret.IsUnknown() {
		resp.Diagnostics.AddAttributeError(
			path.Root("client_secret"),
			"unknown turbonomic api client_secret",
			"the provider cannot create the turbonomic api client; unknown configuration value for the turbonomic api client_secret. "+
				"either target apply the source of the value first, set the value statically in the configuration, or use the TURBO_CLIENT_SECRET environment variable.",
		)
	}

	if config.Role.IsUnknown() {
		resp.Diagnostics.AddAttributeError(
			path.Root("role"),
			"unknown turbonomic api role",
			"the provider cannot create the turbonomic api client; unknown configuration value for the turbonomic api role. "+
				"either target apply the source of the value first, set the value statically in the configuration, or use the TURBO_ROLE environment variable.",
		)
	}

	if resp.Diagnostics.HasError() {
		return
	}

	// Default values to environment variables, but override
	// with Terraform configuration value if set.

	hostname := os.Getenv("TURBO_HOSTNAME")
	username := os.Getenv("TURBO_USERNAME")
	password := os.Getenv("TURBO_PASSWORD")
	clientId := os.Getenv("TURBO_CLIENT_ID")
	clientSecret := os.Getenv("TURBO_CLIENT_SECRET")
	role := os.Getenv("TURBO_ROLE")
	skipverify := false

	if !config.Hostname.IsNull() {
		hostname = config.Hostname.ValueString()
	}

	if !config.Username.IsNull() {
		username = config.Username.ValueString()
	}

	if !config.Password.IsNull() {
		password = config.Password.ValueString()
	}

	if !config.ClientId.IsNull() {
		clientId = config.ClientId.ValueString()
	}

	if !config.ClientSecret.IsNull() {
		clientSecret = config.ClientSecret.ValueString()
	}

	if !config.Role.IsNull() {
		role = config.Role.ValueString()
	}

	if !config.Skipverify.IsNull() {
		skipverify = config.Skipverify.ValueBool()
	}

	if hostname == "" {
		resp.Diagnostics.AddAttributeError(
			path.Root("hostname"),
			"missing turbonomic api hostname",
			"the provider cannot create the turbonomic api client; missing or empty value for the turbonomic api hostname. "+
				"set the hostname value in the configuration or use the TURBO_HOSTNAME environment variable. "+
				"if either is already set, ensure the value is not empty.",
		)
	}

	// OAuth is used, taking precedence over username/password, only when all of
	// client_id, client_secret and role are configured. Otherwise the provider
	// falls back to username/password.
	useOAuth := len(StringsWithValues(clientId, clientSecret, role)) == 3

	if useOAuth {
		// The role must be a known Turbonomic role name (generated.RoleApiDTOName),
		// matched case-sensitively.
		if !generated.RoleApiDTOName(role).Valid() {
			resp.Diagnostics.AddError(
				"invalid attribute value match -> unknown role",
				fmt.Sprintf("attribute role value must be a valid turbonomic role name "+
					"(uppercase, for example ADMINISTRATOR or OBSERVER), got: %s", role),
			)
		}
	} else {
		switch len(StringsWithValues(username, password)) {
		case 0:
			resp.Diagnostics.AddError(
				"missing turbonomic api credentials",
				"configure either all of [client_id, client_secret, role] or both of [username, password]",
			)
		case 1:
			resp.Diagnostics.AddError(
				"invalid attribute combination -> username/password",
				"these attributes must be configured together: [username, password]",
			)
		}
	}

	if resp.Diagnostics.HasError() {
		return
	}

	const apiOrigin = "turbonomic-terraform-provider"

	v1Params := turboclient.ClientParameters{
		Hostname:   hostname,
		Skipverify: skipverify,
		ApiInfo:    turboclient.ApiInfo{ApiOrigin: apiOrigin, Version: p.version},
	}
	v2Params := &v2.ClientParameters{
		Hostname:   hostname,
		Skipverify: skipverify,
		ApiInfo:    v2.ApiInfo{ApiOrigin: apiOrigin, Version: p.version},
	}

	if useOAuth {
		v1Params.OAuthCreds = turboclient.OAuthCreds{
			ClientId:     clientId,
			ClientSecret: clientSecret,
			Role:         turboclient.GetRolefromString(role),
		}
		v2Params.OAuthCreds = v2.OAuthCreds{
			ClientId:     clientId,
			ClientSecret: clientSecret,
			Role:         role,
		}
	} else {
		v1Params.Username = username
		v1Params.Password = password
		v2Params.Username = username
		v2Params.Password = password
	}

	goClientCtx := tflog.NewSubsystem(ctx, "turbo-go-client", tflog.WithLevel(hclog.Debug))
	logAdapter := logger.TfLogAdapter{}

	client, err := turboclient.NewClient(
		&v1Params,
		turboLogging.WithContext(goClientCtx),
		turboLogging.WithLogger(&logAdapter))

	if err != nil {
		resp.Diagnostics.AddError(
			"unable to create turbonomic api client",
			"an unexpected error occurred when creating the turbonomic api client. "+
				"verify that the hostname is reachable and that the credentials are correct.\n\n"+
				"error: "+err.Error(),
		)
		return
	}

	// The v2 client authenticates independently of the v1 client (a second
	// login), because the v1 HTTP client cannot be reused for OAuth.
	v2Client, err := v2.NewClient(v2Params)
	if err != nil {
		resp.Diagnostics.AddWarning(
			"unable to create turbonomic v2 api client",
			"the v2 client could not be initialized. turbo-as-code resources and data sources that depend on it "+
				"(for example groups, targets, users, workflows, schedules, roles, probes and policies) "+
				"will not be available. error: "+err.Error(),
		)
		tflog.Error(ctx, "failed to create v2 client", map[string]interface{}{
			"error": err.Error(),
		})
	} else {
		tflog.Info(ctx, "successfully created v2 client")
	}

	// ResourceData and DataSourceData both receive providerData so all
	// resources and data sources receive the same struct.
	data := &providerData{
		Client:   client,
		V2Client: v2Client,
	}

	resp.DataSourceData = data
	resp.ResourceData = data
}

func StringsWithValues(ss ...string) []string {
	var populatedStrings []string

	for _, s := range ss {
		if s != "" {
			populatedStrings = append(populatedStrings, s)
		}
	}
	return populatedStrings
}

func (p *turbonomicProvider) Resources(ctx context.Context) []func() resource.Resource {
	return []func() resource.Resource{
		NewFilterResource,
		NewGroupResource,
		NewTargetResource,
		NewPlacementPolicyResource,
		NewSettingsPolicyResource,
		NewScheduleResource,
		NewUserResource,
		NewWorkflowResource,
		NewParkingPolicyResource,
	}
}

func (p *turbonomicProvider) DataSources(ctx context.Context) []func() datasource.DataSource {
	return []func() datasource.DataSource{
		NewCloudEntityRecommendationDataSource,
		NewAwsDbInstanceDataSource,
		NewAzurermManagedDiskDataSource,
		NewAwsEbsVolumeDataSource,
		NewGoogleComputeDiskDataSource,
		NewEntityActionsDataSource,
		NewAwsInstanceDataSource,
		NewAzurermLinuxVirtualMachineDataSource,
		NewAzurermWindowsVirtualMachineDataSource,
		NewGoogleComputeInstanceDataSource,
		NewAzurermMssqlDatabaseDataSource,
		NewTargetDataSource,
		NewEntityDataSource,
		NewEntitiesDataSource,
		NewGroupDataSource,
		NewScheduleDataSource,
		NewUserDataSource,
		NewPlacementPolicyDataSource,
		NewSettingsPolicyDataSource,
		NewRoleDataSource,
		NewProbeDataSource,
		NewTimespanDataSource,
		NewWorkflowDataSource,
		NewKubernetesWorkloadDataSource,
		NewKubernetesNamespaceDataSource,
		NewKubernetesPodDataSource,
		NewKubernetesNodeDataSource,
		NewKubernetesVolumeDataSource,
		NewAwsEKSNodeGroupDataSource,
		NewAzurermAKSNodePoolDataSource,
		NewDatabricksClusterDataSource,
		NewGoogleGKENodePoolDataSource,
		NewAwsEKSClusterDataSource,
		NewAzurermAKSClusterDataSource,
	}
}

func New(version, typeName string) func() provider.Provider {
	return func() provider.Provider {
		return &turbonomicProvider{
			version:  version,
			typeName: typeName,
		}
	}
}

func (p *turbonomicProvider) Functions(_ context.Context) []func() function.Function {
	return []func() function.Function{
		NewGetTagFunction,
	}
}
