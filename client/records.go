package client

import (
	"context"
	"net/http"

	"github.com/alserda-nl/go-superspace/models"
)

// RecordsArea holds the calls for the records of a zone.
type RecordsArea struct {
	client *Client
}

// recordBody is the body of a create and of a change.
type recordBody struct {
	Record any `json:"dns_record"`
}

// Get returns a record.
func (a *RecordsArea) Get(ctx context.Context, zoneID, recordID string) (*models.Record, error) {
	return callFor[*models.Record](ctx, a.client, http.MethodGet, recordPath(zoneID, recordID), nil, nil, "dns_record")
}

// Create adds a record to the zone and returns it as the API stored it.
func (a *RecordsArea) Create(ctx context.Context, zoneID string, record models.RecordCreate) (*models.Record, error) {
	return callFor[*models.Record](ctx, a.client, http.MethodPost, recordsPath(zoneID), nil, recordBody{Record: record}, "dns_record")
}

// Update changes the fields of a record that change sets.
func (a *RecordsArea) Update(ctx context.Context, zoneID, recordID string, change models.RecordUpdate) error {
	return a.client.call(ctx, http.MethodPatch, recordPath(zoneID, recordID), nil, recordBody{Record: change}, nil)
}

// Delete removes a record.
func (a *RecordsArea) Delete(ctx context.Context, zoneID, recordID string) error {
	return a.client.call(ctx, http.MethodDelete, recordPath(zoneID, recordID), nil, nil, nil)
}

func recordsPath(zoneID string) []string {
	return []string{zonesKey, zoneID, "records"}
}

func recordPath(zoneID, recordID string) []string {
	return append(recordsPath(zoneID), recordID)
}
