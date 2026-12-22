package e2e

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"testing"

	"github.com/alserda-nl/go-superspace/client"
	"github.com/alserda-nl/go-superspace/models"
)

// atOnce is how many records the scenario of calls at the same moment works on.
const atOnce = 10

type recordsStage struct {
	*stage

	// records holds the records the steps created, in their order.
	records []models.Record
	read    []models.Record
}

func newRecordsStage(t *testing.T) (*recordsStage, *recordsStage, *recordsStage) {
	s := &recordsStage{stage: newStage(t)}

	return s, s, s
}

func (s *recordsStage) and() *recordsStage { return s }

func (s *recordsStage) address(prefix string) models.RecordCreate {
	return models.RecordCreate{
		Type:  models.TypeA,
		Name:  s.name(prefix),
		Value: "192.0.2.1",
		TTL:   300,
	}
}

func (s *recordsStage) alias(prefix, host string) models.RecordCreate {
	return models.RecordCreate{
		Type:  models.TypeCNAME,
		Name:  s.name(prefix),
		Value: host,
		TTL:   300,
	}
}

func (s *recordsStage) text(prefix string) models.RecordCreate {
	return models.RecordCreate{
		Type:  models.TypeTXT,
		Name:  s.name(prefix),
		Value: "text",
		TTL:   300,
	}
}

// of returns a record of the type on the name the scenarios of two types share.
func (s *recordsStage) of(recordType string) models.RecordCreate {
	switch recordType {
	case "A":
		return s.address("shared")
	case "CNAME":
		return s.alias("shared", "a.example.org")
	default:
		return s.text("shared")
	}
}

// last returns the record created last.
func (s *recordsStage) last() models.Record {
	s.require.NotEmpty(s.records)
	return s.records[len(s.records)-1]
}

func (s *recordsStage) a_record(record models.RecordCreate) *recordsStage {
	s.a_record_is_created(record)
	s.require.NoError(s.err)
	return s
}

func (s *recordsStage) it_was_deleted() *recordsStage {
	s.require.NoError(s.delete(s.t.Context(), s.last().ID))
	return s
}

func (s *recordsStage) a_redirect_manages_it() *recordsStage {
	s.target.fake.LockForRedirect(s.target.zone.ID, s.last().ID)
	s.keepsZone = true
	return s
}

func (s *recordsStage) the_platform_wrote_a_record_with_a_site_and_one_of_type_7() *recordsStage {
	for _, record := range []models.Record{
		{
			Type:  models.TypeA,
			Name:  s.name("site"),
			Value: "192.0.2.1",
			Site:  json.RawMessage(`{"id":"00000000-0000-4000-8000-000000000001"}`),
		},
		{
			Type:  models.TypePullZone,
			Name:  s.name("pull"),
			Value: "host.example.org",
		},
	} {
		s.records = append(s.records, s.target.fake.SeedRecord(s.target.zone.ID, record))
	}

	return s
}

func (s *recordsStage) a_record_is_created(record models.RecordCreate) *recordsStage {
	var created *models.Record
	created, s.err = s.create(s.t.Context(), record)
	if s.err == nil {
		s.records = append(s.records, *created)
	}

	return s
}

func (s *recordsStage) the_records_are_read() *recordsStage {
	for _, record := range s.records {
		read, err := s.client.Records.Get(s.t.Context(), s.target.zone.ID, record.ID)
		s.require.NoError(err)
		s.read = append(s.read, *read)
	}

	return s
}

func (s *recordsStage) its_value_is_changed(value string) *recordsStage {
	s.err = s.change(s.t.Context(), s.last().ID, models.RecordUpdate{Value: &value})
	return s
}

func (s *recordsStage) its_ttl_is_changed(ttl int) *recordsStage {
	s.err = s.change(s.t.Context(), s.last().ID, models.RecordUpdate{TTL: &ttl})
	return s
}

func (s *recordsStage) it_is_deleted() *recordsStage {
	s.err = s.delete(s.t.Context(), s.last().ID)
	return s
}

// together runs call for every number up to atOnce at the same moment, and requires each to succeed.
func (s *recordsStage) together(call func(number int) error) {
	errs := make([]error, atOnce)
	var all sync.WaitGroup
	for number := range atOnce {
		all.Go(func() { errs[number] = call(number) })
	}
	all.Wait()

	for _, err := range errs {
		s.require.NoError(err)
	}
}

func (s *recordsStage) ten_records_are_created_at_once() *recordsStage {
	s.records = make([]models.Record, atOnce)
	s.together(func(number int) error {
		created, err := s.create(s.t.Context(), s.address(fmt.Sprintf("many-%d", number)))
		if err != nil {
			return err
		}
		s.records[number] = *created
		return nil
	})

	return s
}

func (s *recordsStage) they_are_changed_at_once(value string) *recordsStage {
	s.together(func(number int) error {
		return s.change(s.t.Context(), s.records[number].ID, models.RecordUpdate{Value: &value})
	})

	return s
}

func (s *recordsStage) they_are_deleted_at_once() *recordsStage {
	s.together(func(number int) error {
		return s.delete(s.t.Context(), s.records[number].ID)
	})

	return s
}

func (s *recordsStage) the_record_reads_as(value string, ttl int) *recordsStage {
	s.require.NoError(s.err)

	read, err := s.client.Records.Get(s.t.Context(), s.target.zone.ID, s.last().ID)
	s.require.NoError(err)
	s.assert.Equal(s.last().Name, read.Name)
	s.assert.Equal(value, read.Value)
	s.assert.Equal(ttl, read.TTL)
	return s
}

func (s *recordsStage) the_record_is_gone() *recordsStage {
	s.require.NoError(s.err)

	_, err := s.client.Records.Get(s.t.Context(), s.target.zone.ID, s.last().ID)
	s.assert.ErrorIs(err, client.ErrNotFound)
	return s
}

// the_change_sent_only checks the body of the change, which only the fake can show.
func (s *recordsStage) the_change_sent_only(body string) *recordsStage {
	if s.target.fake == nil {
		return s
	}

	changes := s.sent(http.MethodPatch)
	s.require.Len(changes, 1)
	s.assert.JSONEq(body, string(changes[0].Body))
	return s
}

func (s *recordsStage) the_zone_holds_n_records_of_the_run(count int) *recordsStage {
	s.assert.Len(s.ownRecords(s.t.Context()), count)
	return s
}

func (s *recordsStage) each_has_its_own_id() *recordsStage {
	s.require.Len(s.records, 2)
	s.assert.NotEqual(s.records[0].ID, s.records[1].ID)
	return s
}

func (s *recordsStage) the_zone_holds_the_ten_with(value string) *recordsStage {
	values := map[string]string{}
	for _, record := range s.ownRecords(s.t.Context()) {
		values[record.ID] = record.Value
	}

	s.assert.Len(values, atOnce)
	for _, record := range s.records {
		s.assert.Equal(value, values[record.ID], "the value of %q", record.Name)
	}

	return s
}

func (s *recordsStage) the_create_is_refused_with(text string) *recordsStage {
	apiErr := s.checkRefusal(http.StatusUnprocessableEntity)
	s.assert.Equal([]string{text}, apiErr.Messages)
	return s
}

func (s *recordsStage) the_change_is_refused_with_the_code(code string) *recordsStage {
	apiErr := s.checkRefusal(http.StatusUnprocessableEntity)
	s.assert.Equal(code, apiErr.Code)
	return s
}

func (s *recordsStage) the_delete_is_not_found() *recordsStage {
	s.assert.ErrorIs(s.err, client.ErrNotFound)
	return s
}

func (s *recordsStage) the_first_has_a_site() *recordsStage {
	s.require.Len(s.read, 2)
	s.assert.True(s.read[0].HasSite())
	return s
}

func (s *recordsStage) the_second_is_of_a_type_a_client_cannot_create() *recordsStage {
	s.require.Len(s.read, 2)
	s.assert.Equal(models.TypePullZone, s.read[1].Type)
	s.assert.False(s.read[1].Type.Creatable())
	return s
}
