// Copyright (c) IBM Corporation
// SPDX-License-Identifier: Apache-2.0

package provider

import (
	"context"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	turboclient "github.com/IBM/turbonomic-go-client"
	"github.com/IBM/turbonomic-go-client/api/generated"
	v2 "github.com/IBM/turbonomic-go-client/v2"
)

const (
	VirtualMachineSpecEntityType = "VirtualMachineSpec"

	// databricksSpecAspect is the aspect that carries instance type and min/max/desired sizes of a VM spec.
	databricksSpecAspect = "virtualMachineSpecAspect"

	databricksDriverSuffix     = " [Driver]"
	databricksWorkersSuffix    = " [Workers]"
	databricksSingleNodeSuffix = " [Single Node]"

	databricksWorkspaceTargetType = "Databricks Workspace"

	databricksWorkspaceURLField = "workspaceUrl"
)

// normalizeWorkspaceURL makes workspace URLs comparable: it ignores case, surrounding spaces and trailing slashes.
func normalizeWorkspaceURL(u string) string {
	return strings.TrimRight(strings.ToLower(strings.TrimSpace(u)), "/")
}

// findDatabricksWorkspaceTarget returns the UUID of the Databricks Workspace target whose
// workspaceUrl input field matches the given workspace URL.
func findDatabricksWorkspaceTarget(ctx context.Context, client *v2.Client, workspaceURL string) (string, error) {
	if client == nil {
		return "", fmt.Errorf("the turbonomic v2 api client is not available")
	}

	want := normalizeWorkspaceURL(workspaceURL)

	var cursor *string
	for {
		targets, next, err := client.Targets().List(ctx, &generated.GetTargetsParams{
			Cursor: cursor,
		})
		if err != nil {
			return "", fmt.Errorf("unable to list databricks workspace targets: %w", err)
		}

		for _, t := range targets {
			if t.Type != databricksWorkspaceTargetType || t.Uuid == nil || t.InputFields == nil {
				continue
			}
			for _, f := range *t.InputFields {
				if f.Name != nil && f.Value != nil &&
					*f.Name == databricksWorkspaceURLField && normalizeWorkspaceURL(*f.Value) == want {
					return *t.Uuid, nil
				}
			}
		}

		if next == nil || *next == "" {
			break
		}
		cursor = next
	}

	return "", fmt.Errorf("no databricks workspace target found for workspace_url %q", workspaceURL)
}

// getDatabricksWorkspaceURL returns the workspaceUrl input field of the given Databricks Workspace target.
func getDatabricksWorkspaceURL(ctx context.Context, client *v2.Client, targetUUID string) (string, error) {
	if client == nil {
		return "", fmt.Errorf("the turbonomic v2 api client is not available")
	}
	target, err := client.Targets().Get(ctx, targetUUID, nil)
	if err != nil {
		return "", fmt.Errorf("unable to get databricks workspace target %s: %w", targetUUID, err)
	}
	if target.InputFields != nil {
		for _, f := range *target.InputFields {
			if f.Name != nil && f.Value != nil && *f.Name == databricksWorkspaceURLField {
				return *f.Value, nil
			}
		}
	}
	return "", fmt.Errorf("databricks workspace target %s has no %s field", targetUUID, databricksWorkspaceURLField)
}

// databricksClusterIDs returns the Databricks cluster IDs found in the vendor IDs of a spec. A vendor ID looks like
// azure::DATABRICKS::WORKSPACE::<workspace-id>::CLUSTER::<cluster-id>::<DRIVER|WORKERS|SINGLE_NODE>.
func databricksClusterIDs(vendorIDs map[string]string) []string {
	var ids []string
	for _, v := range vendorIDs {
		parts := strings.Split(v, "::")
		for i := 0; i+1 < len(parts); i++ {
			if strings.EqualFold(parts[i], "CLUSTER") {
				ids = append(ids, parts[i+1])
				break
			}
		}
	}
	return ids
}

// findDatabricksSpec searches for the VirtualMachineSpec with the given display name that was
// discovered by the given target. When targetUUID is empty, any Databricks Workspace target matches.
// When clusterID is not empty, only specs that belong to that Databricks cluster match.
func findDatabricksSpec(client turboclient.T8cClient, specName, targetUUID, clusterID string) (turboclient.SearchResults, error) {
	results, err := client.SearchEntityByName(turboclient.SearchRequest{
		Name:          specName,
		EntityType:    VirtualMachineSpecEntityType,
		CaseSensitive: true,
		CommonReqParams: turboclient.CommonReqParams{
			QueryParameters: map[string]string{"aspect_names": databricksSpecAspect},
		},
	})
	if err != nil {
		return nil, fmt.Errorf("unable to search turbonomic for %q: %w", specName, err)
	}

	matches := turboclient.SearchResults{}
	for _, r := range results {
		if r.DisplayName != specName {
			continue
		}
		if targetUUID != "" && r.DiscoveredBy.UUID != targetUUID {
			continue
		}
		if targetUUID == "" && r.DiscoveredBy.Type != databricksWorkspaceTargetType {
			continue
		}
		if clusterID != "" && !slices.ContainsFunc(databricksClusterIDs(r.VendorIds), func(id string) bool {
			return strings.EqualFold(id, clusterID)
		}) {
			continue
		}
		matches = append(matches, r)
	}
	if len(matches) > 1 {
		return nil, databricksAmbiguousSpecError(specName, matches)
	}
	return matches, nil
}

// databricksAmbiguousSpecError explains why several specs match and how to select one:
// workspace_url only helps when the duplicates live in different workspaces, otherwise cluster_id is needed.
func databricksAmbiguousSpecError(specName string, matches turboclient.SearchResults) error {
	sameWorkspace := true
	var clusterIDs []string
	for _, m := range matches {
		if m.DiscoveredBy.UUID != matches[0].DiscoveredBy.UUID {
			sameWorkspace = false
		}
		clusterIDs = append(clusterIDs, databricksClusterIDs(m.VendorIds)...)
	}

	if !sameWorkspace {
		return fmt.Errorf("multiple entities named %q found for the databricks workspace target(s); set workspace_url to select one", specName)
	}
	if len(clusterIDs) > 0 {
		return fmt.Errorf("multiple entities named %q found in the same databricks workspace (target %q); "+
			"workspace_url cannot disambiguate them, set cluster_id to select one of: %s",
			specName, matches[0].DiscoveredBy.DisplayName, strings.Join(clusterIDs, ", "))
	}
	return fmt.Errorf("multiple entities named %q found in the same databricks workspace (target %q); "+
		"workspace_url cannot disambiguate them, rename the clusters so that their names are unique within the workspace",
		specName, matches[0].DiscoveredBy.DisplayName)
}

// getReadyScaleActions returns the pending SCALE actions of an entity.
func getReadyScaleActions(ctx context.Context, client *v2.Client, entityUUID string) ([]generated.ActionApiDTO, error) {
	if client == nil {
		return nil, fmt.Errorf("the turbonomic v2 api client is not available")
	}
	states := []generated.ActionState{generated.ActionStateREADY}
	actionTypes := []generated.ActionType{generated.ActionTypeSCALE}

	actions, _, err := client.Actions().ListByEntity(ctx, entityUUID, generated.ActionApiInputDTO{
		ActionStateList: &states,
		ActionTypeList:  &actionTypes,
	}, nil)
	return actions, err
}

// databricksSpecRecommendation is the part of the pending SCALE actions that Turbonomic recommends for a spec.
type databricksSpecRecommendation struct {
	InstanceType string
	CountDelta   int
}

// parseNodeCount parses a node count from the current/new value of an action. Turbonomic may format
// counts as decimals ("4.0").
func parseNodeCount(s string) (int, bool) {
	f, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil || f < 0 || f > math.MaxInt32 || f != math.Trunc(f) {
		return 0, false
	}
	return int(f), true
}

// databricksRecommendation derives the recommended instance type and node count change from pending
// SCALE actions of a VM spec.
func databricksRecommendation(actions []generated.ActionApiDTO, currentType string) databricksSpecRecommendation {
	var rec databricksSpecRecommendation
	for _, a := range actions {
		if a.NewEntity != nil && a.NewEntity.DisplayName != nil {
			if newType := *a.NewEntity.DisplayName; newType != "" && newType != currentType && rec.InstanceType == "" {
				rec.InstanceType = newType
			}
		}

		if a.NewEntity != nil || a.CurrentEntity != nil {
			continue
		}
		if a.CurrentValue == nil || a.NewValue == nil {
			continue
		}
		cur, curOk := parseNodeCount(*a.CurrentValue)
		next, nextOk := parseNodeCount(*a.NewValue)
		if curOk && nextOk && rec.CountDelta == 0 {
			rec.CountDelta = next - cur
		}
	}
	return rec
}

// shiftWorkerCount applies a node count change to a worker count and never goes below one worker.
func shiftWorkerCount(current int64, delta int) int64 {
	if delta == 0 {
		return current
	}
	return max(current+int64(delta), 1)
}
