package e2e

import (
	"net/http"
	"testing"

	"github.com/alserda-nl/go-superspace/cases"
)

func TestCases_TheAPIAnswersEveryRowAsTheTableSays(t *testing.T) {
	// The table says what the API does with a create and a change; this holds the API to it.
	table := newStage(t)

	for _, row := range cases.All() {
		limited := false
		t.Run(row.Name, func(t *testing.T) {
			given, when, then := newCasesStage(t, table, row)
			defer func() { limited = given.limited }()

			when.the_create_is_sent()

			then.it_is_answered_as_the_row_says()

			when.the_rows_change_is_sent()

			then.the_change_is_answered_as_the_row_says()

			when.the_record_is_deleted()

			then.the_delete_is_accepted()
		})
		if limited {
			break
		}
	}
}

func TestCases_TheFakeStoresWhatNormalizeGivesAsTheSame(t *testing.T) {
	// A row sends a raw spelling as JSON; a caller sends the form normalize gives, through the client.
	skipUnlessFake(t)
	table := newStage(t)

	for _, row := range cases.All() {
		if row.Kind != cases.Sent || row.Status != http.StatusOK {
			continue
		}

		t.Run(row.Name, func(t *testing.T) {
			given, when, then := newCasesStage(t, table, row)

			given.the_row_in_the_form_normalize_gives()

			when.the_row_is_created_through_the_client()

			then.it_is_stored_as_what_normalize_counts_as_the_same().
				and().it_holds_the_fields_beside_its_name_and_value()

			when.the_record_is_deleted()

			then.the_delete_is_accepted()
		})
	}
}
