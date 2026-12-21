// Copyright (c) IBM Corporation
// SPDX-License-Identifier: Apache-2.0

package v2

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"

	"github.com/IBM/turbonomic-go-client/api/generated"
)

// ActionsClient provides access to Turbonomic actions
type ActionsClient struct {
	client *Client
}

// Actions returns a client for retrieving actions
func (c *Client) Actions() *ActionsClient {
	return &ActionsClient{client: c}
}

// ListByEntity retrieves the actions of an entity that match the given filter,
// for example SCALE actions in the READY state.
func (ac *ActionsClient) ListByEntity(ctx context.Context, entityUUID string, filter generated.ActionApiInputDTO, params *generated.GetActionsByEntityUuidParams) ([]generated.ActionApiDTO, *string, error) {
	if params == nil {
		params = &generated.GetActionsByEntityUuidParams{}
	}

	resp, err := ac.client.api.GetActionsByEntityUuid(ctx, entityUUID, params, generated.GetActionsByEntityUuidJSONRequestBody(filter))
	if err != nil {
		return nil, nil, fmt.Errorf("failed to get actions for entity: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return nil, nil, fmt.Errorf("get actions for entity failed with status %d: %s", resp.StatusCode, string(body))
	}

	var actions []generated.ActionApiDTO
	if err := json.NewDecoder(resp.Body).Decode(&actions); err != nil {
		return nil, nil, fmt.Errorf("failed to decode actions response: %w", err)
	}

	// Extract cursor from response headers if available
	var nextCursor *string
	if cursorHeader := resp.Header.Get("X-Next-Cursor"); cursorHeader != "" {
		nextCursor = &cursorHeader
	}

	return actions, nextCursor, nil
}
