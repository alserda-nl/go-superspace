package e2e

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/alserda-nl/go-superspace/cases"
	"github.com/alserda-nl/go-superspace/models"
	"github.com/alserda-nl/go-superspace/normalize"
)

// casesStage sends one row of the table and compares the API's answers with it.
type casesStage struct {
	*stage

	// table is the stage of the whole table, which removes what a row leaves behind.
	table   *stage
	row     cases.Case
	status  int
	answer  map[string]any
	created any
	// record is what the client returned for the row.
	record *models.Record
}

// newCasesStage returns the stages of one row, on the stage of the whole table, failing t.
func newCasesStage(t *testing.T, table *stage, row cases.Case) (*casesStage, *casesStage, *casesStage) {
	s := &casesStage{
		stage: &stage{
			t:       t,
			assert:  assert.New(t),
			require: require.New(t),
			target:  table.target,
			client:  table.client,
		},
		table: table,
		row:   inTarget(table, row),
	}

	return s, s, s
}

// inTarget writes the run's label and the zone's name into the row's strings.
func inTarget(s *stage, row cases.Case) cases.Case {
	replacer := strings.NewReplacer("probe", s.target.label, cases.Zone, s.target.zone.Name)
	fields := func(from map[string]any) map[string]any {
		to := make(map[string]any, len(from))
		for name, value := range from {
			if text, ok := value.(string); ok {
				value = replacer.Replace(text)
			}
			to[name] = value
		}

		return to
	}
	texts := func(from []string) []string {
		to := make([]string, len(from))
		for i, text := range from {
			to[i] = replacer.Replace(text)
		}

		return to
	}

	row.Send, row.Stored, row.Errors = fields(row.Send), fields(row.Stored), texts(row.Errors)
	if row.Change != nil {
		row.Change = &cases.Change{
			Send:   fields(row.Change.Send),
			Status: row.Change.Status,
			Stored: fields(row.Change.Stored),
			Errors: texts(row.Change.Errors),
		}
	}

	return row
}

func (s *casesStage) and() *casesStage { return s }

func (s *casesStage) zonePath() string {
	return "/dns_zones/" + s.target.zone.ID
}

func (s *casesStage) recordPath() string {
	return s.zonePath() + "/records/" + s.createdID()
}

func (s *casesStage) createdID() string {
	fields, ok := s.created.(map[string]any)
	s.require.True(ok, "not an object: %v", s.created)
	id, ok := fields["id"].(string)
	s.require.True(ok, "no ID: %v", s.created)
	// An empty ID would address the list of records.
	s.require.NotEmpty(id)

	return id
}

// send sends record as a create or a change does.
func (s *casesStage) send(method, path string, record map[string]any) {
	body, err := json.Marshal(map[string]any{"dns_record": record})
	s.require.NoError(err)

	s.status, s.answer = s.raw(method, path, string(body))
}

func (s *casesStage) read(path, member string) any {
	status, answered := s.raw(http.MethodGet, path, "")
	s.require.Equal(http.StatusOK, status, "reading %s: %v", path, answered)

	return answered[member]
}

// sentType returns the type the row sends, an A record's when it sends none.
func (s *casesStage) sentType() models.RecordType {
	number, _ := s.row.Send["record_type"].(int)

	return models.RecordType(number)
}

// the_row_in_the_form_normalize_gives rewrites the name and the value the row sends.
func (s *casesStage) the_row_in_the_form_normalize_gives() *casesStage {
	sent, ok := s.row.Send["name"].(string)
	s.require.True(ok, "no name: %v", s.row.Send)
	name, err := normalize.Name(s.target.zone.Name, sent)
	s.require.NoError(err)
	s.row.Send["name"] = name

	if value, ok := s.row.Send["value"].(string); ok {
		s.row.Send["value"] = normalize.Value(s.sentType(), value)
	}

	return s
}

func (s *casesStage) the_create_is_sent() *casesStage {
	s.send(http.MethodPost, s.zonePath()+"/records", s.row.Send)

	// A record is remembered before anything is checked, so that the table's stage removes it.
	s.created = s.answer["dns_record"]
	if fields, ok := s.created.(map[string]any); ok {
		if id, ok := fields["id"].(string); ok {
			s.table.track(id)
		}
	}

	return s
}

// the_row_is_created_through_the_client sends the row as a caller does, in a models.RecordCreate.
func (s *casesStage) the_row_is_created_through_the_client() *casesStage {
	encoded, err := json.Marshal(s.row.Send)
	s.require.NoError(err)
	var record models.RecordCreate
	s.require.NoError(json.Unmarshal(encoded, &record), "the row as a models.RecordCreate")

	s.record, s.err = s.table.create(s.t.Context(), record)
	s.require.NoError(s.err)
	s.created = map[string]any{"id": s.record.ID}

	return s
}

func (s *casesStage) it_is_answered_as_the_row_says() *casesStage {
	s.require.Equal(s.row.Status, s.status, "the answer: %v", s.answer)
	if s.row.Status != http.StatusOK {
		s.assert.Equal(anySlice(s.row.Errors), s.answer["errors"])
		code, _ := s.answer["code"].(string)
		s.assert.Equal(s.row.Code, code)
		return s
	}

	s.holds(s.row.Stored, s.created)
	s.assert.Equal(s.created, s.read(s.recordPath(), "dns_record"))

	zone, ok := s.read(s.zonePath(), "dns_zone").(map[string]any)
	s.require.True(ok)
	s.assert.Contains(zone["records"], s.created)
	return s
}

func (s *casesStage) it_is_stored_as_what_normalize_counts_as_the_same() *casesStage {
	sentName, _ := s.row.Send["name"].(string)
	s.assert.True(normalize.SameName(s.target.zone.Name, sentName, s.record.Name), "name %q and %q", sentName, s.record.Name)

	sentValue, _ := s.row.Send["value"].(string)
	s.assert.True(normalize.SameValue(s.sentType(), sentValue, s.record.Value), "value %q and %q", sentValue, s.record.Value)

	return s
}

// it_holds_the_fields_beside_its_name_and_value checks them against what the row says is stored.
func (s *casesStage) it_holds_the_fields_beside_its_name_and_value() *casesStage {
	actual := map[string]any{
		"record_type": s.record.Type,
		"ttl":         s.record.TTL,
		"priority":    s.record.Priority,
		"weight":      s.record.Weight,
		"port":        s.record.Port,
		"flags":       s.record.Flags,
		"record_tag":  s.record.Tag,
	}
	expected := map[string]any{}
	for field := range actual {
		if stored, ok := s.row.Stored[field]; ok {
			expected[field] = stored
		}
	}

	// As the API would give them, so that a number compares as one.
	encoded, err := json.Marshal(actual)
	s.require.NoError(err)
	var returned map[string]any
	s.require.NoError(json.Unmarshal(encoded, &returned))
	s.holds(expected, returned)

	return s
}

// the_rows_change_is_sent does nothing for a row without a change.
func (s *casesStage) the_rows_change_is_sent() *casesStage {
	if s.row.Change == nil {
		return s
	}

	s.require.NoError(s.target.writable(s.createdID()))
	s.send(http.MethodPatch, s.recordPath(), s.row.Change.Send)

	return s
}

func (s *casesStage) the_change_is_answered_as_the_row_says() *casesStage {
	change := s.row.Change
	if change == nil {
		return s
	}

	s.require.Equal(change.Status, s.status, "the answer: %v", s.answer)
	actual := s.read(s.recordPath(), "dns_record")
	if change.Status != http.StatusAccepted {
		s.assert.Equal(anySlice(change.Errors), s.answer["errors"])
		s.assert.Equal(s.created, actual)
		return s
	}
	s.holds(change.Stored, actual)
	return s
}

// the_record_is_deleted does nothing for a row that made no record.
func (s *casesStage) the_record_is_deleted() *casesStage {
	if s.created == nil {
		return s
	}

	s.require.NoError(s.target.writable(s.createdID()))
	s.status, s.answer = s.raw(http.MethodDelete, s.recordPath(), "")

	return s
}

func (s *casesStage) the_delete_is_accepted() *casesStage {
	if s.created != nil {
		s.assert.Equal(http.StatusAccepted, s.status, "the answer: %v", s.answer)
	}

	return s
}

// holds requires every field of expected to be present in actual and equal to it.
func (s *casesStage) holds(expected map[string]any, actual any) {
	encoded, err := json.Marshal(expected)
	s.require.NoError(err)
	var wanted map[string]any
	s.require.NoError(json.Unmarshal(encoded, &wanted))

	fields, ok := actual.(map[string]any)
	s.require.True(ok, "not an object: %v", actual)
	for name, value := range wanted {
		s.require.Contains(fields, name)
		s.assert.Equal(value, fields[name], name)
	}
}

func anySlice(texts []string) []any {
	converted := make([]any, 0, len(texts))
	for _, text := range texts {
		converted = append(converted, text)
	}

	return converted
}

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
