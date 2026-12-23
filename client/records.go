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

// recordKey is the member a record comes in, in a request and in an answer.
const recordKey = "dns_record"

// recordBody is the body of a create and of a change.
type recordBody struct {
	Record any `json:"dns_record"`
}

// Get returns a record.
func (a *RecordsArea) Get(ctx context.Context, zoneID, recordID string) (*models.Record, error) {
	return callFor[*models.Record](ctx, a.client, http.MethodGet, recordPath(zoneID, recordID), nil, nil, recordKey, "id")
}

// Create adds a record, also when the zone holds an equal one, and returns it as the API stored
// it. After a 5xx, no answer or an answer it cannot read, the API may have stored it: read the
// zone before creating it again. Package normalize gives the form of a name and a value to send.
func (a *RecordsArea) Create(ctx context.Context, zoneID string, record models.RecordCreate) (*models.Record, error) {
	return callFor[*models.Record](ctx, a.client, http.MethodPost, recordsPath(zoneID), nil, recordBody{Record: record}, recordKey, "id")
}

// Update changes the fields of a record that change sets.
func (a *RecordsArea) Update(ctx context.Context, zoneID, recordID string, change models.RecordUpdate) error {
	return a.client.callWithoutResult(ctx, http.MethodPatch, recordPath(zoneID, recordID), recordBody{Record: change})
}

// Delete removes a record. It is sent again after a 5xx, so ErrNotFound can mean that this call
// removed the record.
func (a *RecordsArea) Delete(ctx context.Context, zoneID, recordID string) error {
	return a.client.callWithoutResult(ctx, http.MethodDelete, recordPath(zoneID, recordID), nil)
}

func recordsPath(zoneID string) []string {
	return []string{zonesKey, zoneID, "records"}
}

func recordPath(zoneID, recordID string) []string {
	return append(recordsPath(zoneID), recordID)
}
