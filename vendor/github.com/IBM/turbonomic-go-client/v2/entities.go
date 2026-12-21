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

// APIError is returned when the Turbonomic API answers with an unexpected HTTP
// status. Use errors.As to read the status code.
type APIError struct {
	// Operation describes the failed call, for example "get entity".
	Operation string
	// StatusCode is the HTTP status of the response.
	StatusCode int
	// Body is the raw response body.
	Body string
}

// Error implements the error interface.
func (e *APIError) Error() string {
	return fmt.Sprintf("%s failed with status %d: %s", e.Operation, e.StatusCode, e.Body)
}

// EntityCloudAspect holds the cloud placement of an entity. The generated
// EntityAspect model only has the fields of the aspect base class, so the cloud
// aspect is decoded separately.
type EntityCloudAspect struct {
	BusinessAccount *generated.BaseApiDTO `json:"businessAccount,omitempty"`
	Region          *generated.BaseApiDTO `json:"region,omitempty"`
	Template        *generated.BaseApiDTO `json:"template,omitempty"`
}

// Entity is a generated.ServiceEntityApiDTO together with its decoded cloud aspect.
type Entity struct {
	generated.ServiceEntityApiDTO

	// CloudAspect is nil when the response has no cloud aspect.
	CloudAspect *EntityCloudAspect `json:"-"`
}

// UnmarshalJSON decodes the entity and its cloud aspect.
func (e *Entity) UnmarshalJSON(data []byte) error {
	if err := json.Unmarshal(data, &e.ServiceEntityApiDTO); err != nil {
		return err
	}

	var aspects struct {
		Aspects struct {
			CloudAspect *EntityCloudAspect `json:"cloudAspect"`
		} `json:"aspects"`
	}
	if err := json.Unmarshal(data, &aspects); err != nil {
		return err
	}
	e.CloudAspect = aspects.Aspects.CloudAspect
	return nil
}

// EntitiesClient provides read operations for Turbonomic entities.
type EntitiesClient struct {
	client *Client
}

// Entities returns a client for reading entities.
func (c *Client) Entities() *EntitiesClient {
	return &EntitiesClient{client: c}
}

// Get retrieves an entity by UUID, with its aspects when includeAspects is set.
// A non-200 response, such as 404 for an unknown UUID, is returned as an *APIError.
func (ec *EntitiesClient) Get(ctx context.Context, entityUUID string, includeAspects bool) (*Entity, error) {
	params := &generated.GetEntityByUuidParams{
		IncludeAspects: &includeAspects,
	}

	resp, err := ec.client.api.GetEntityByUuid(ctx, entityUUID, params)
	if err != nil {
		return nil, fmt.Errorf("failed to get entity: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return nil, &APIError{Operation: "get entity", StatusCode: resp.StatusCode, Body: string(body)}
	}

	var entity Entity
	if err := json.NewDecoder(resp.Body).Decode(&entity); err != nil {
		return nil, fmt.Errorf("failed to decode entity response: %w", err)
	}

	return &entity, nil
}

// Search retrieves one page of objects matching params (GET /search). The API
// requires params.Types or a group type. The returned cursor is nil on the last
// page; pass it as params.Cursor to fetch the next one. A non-200 response is
// returned as an *APIError.
func (ec *EntitiesClient) Search(ctx context.Context, params *generated.GetSearchResultsParams) ([]Entity, *string, error) {
	if params == nil {
		params = &generated.GetSearchResultsParams{}
	}

	resp, err := ec.client.api.GetSearchResults(ctx, params)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to search entities: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return nil, nil, &APIError{Operation: "search entities", StatusCode: resp.StatusCode, Body: string(body)}
	}

	var entities []Entity
	if err := json.NewDecoder(resp.Body).Decode(&entities); err != nil {
		return nil, nil, fmt.Errorf("failed to decode search response: %w", err)
	}

	// The next page cursor, if any, is returned in a response header.
	var nextCursor *string
	if cursorHeader := resp.Header.Get("X-Next-Cursor"); cursorHeader != "" {
		nextCursor = &cursorHeader
	}

	return entities, nextCursor, nil
}
