package e2e

import (
	"fmt"
	"net/http"
	"path"
	"strings"
	"testing"

	"github.com/alserda-nl/go-superspace/client"
	"github.com/alserda-nl/go-superspace/fakesuperspace"
	"github.com/alserda-nl/go-superspace/models"
)

// resilienceStage drives the retries, the log and the API's refusals.
type resilienceStage struct {
	*stage

	status   int
	answered map[string]any
}

func newResilienceStage(t *testing.T) (*resilienceStage, *resilienceStage, *resilienceStage) {
	s := &resilienceStage{stage: newStage(t)}

	return s, s, s
}

func (s *resilienceStage) and() *resilienceStage { return s }

func (s *resilienceStage) the_api_answers_with_status_n_times(status, times int) *resilienceStage {
	s.target.fake.FailNext(status, times)
	return s
}

func (s *resilienceStage) the_api_fails_with_status_after_the_write(status int) *resilienceStage {
	s.target.fake.FailNextAfterWrite(status, 1)
	return s
}

func (s *resilienceStage) a_record_is_created() *resilienceStage {
	_, s.err = s.create(s.t.Context(), models.RecordCreate{
		Type:  models.TypeTXT,
		Name:  s.name("retry"),
		Value: "text",
		TTL:   300,
	})

	return s
}

func (s *resilienceStage) the_zone_is_read() *resilienceStage {
	_, s.err = s.client.Zones.Get(s.t.Context(), s.target.zone.ID)
	return s
}

func (s *resilienceStage) the_zones_are_listed_with_a_wrong_key() *resilienceStage {
	_, s.err = s.newClient("wrong-key").Zones.List(s.t.Context())
	return s
}

func (s *resilienceStage) an_unknown_path_is_asked_for() *resilienceStage {
	s.status, s.answered = s.raw(http.MethodGet, "/nope", "")
	return s
}

func (s *resilienceStage) a_record_is_sent_without_its_wrapper() *resilienceStage {
	body := fmt.Sprintf(`{"record_type":3,"name":"%s","value":"text","ttl":300}`, s.name("raw"))
	s.status, s.answered = s.raw(http.MethodPost, path.Join("/dns_zones", s.target.zone.ID, "records"), body)
	return s
}

func (s *resilienceStage) the_call_succeeds() *resilienceStage {
	s.require.NoError(s.err)
	return s
}

func (s *resilienceStage) the_call_fails_with_status(status int) *resilienceStage {
	_ = s.checkRefusal(status)
	return s
}

func (s *resilienceStage) the_key_is_refused() *resilienceStage {
	s.assert.ErrorIs(s.err, client.ErrUnauthorized)
	return s
}

func (s *resilienceStage) the_answer_is_a_json_refusal_with_status(status int) *resilienceStage {
	s.assert.Equal(status, s.status)
	s.assert.Contains(s.answered, "error")
	return s
}

func (s *resilienceStage) the_api_got_n_requests(method string, count int) *resilienceStage {
	s.assert.Len(s.sent(method), count, "the %s requests", method)
	return s
}

func (s *resilienceStage) both_had_one_body() *resilienceStage {
	posts := s.sent(http.MethodPost)
	s.require.Len(posts, 2)
	s.assert.Equal(string(posts[0].Body), string(posts[1].Body))
	return s
}

func (s *resilienceStage) the_zone_holds_n_records_of_the_run(count int) *resilienceStage {
	s.assert.Len(s.ownRecords(s.t.Context()), count)
	return s
}

func (s *resilienceStage) the_log_warns_of_the_wait() *resilienceStage {
	s.assert.Regexp(`level=WARN msg="superspace answered 429, waiting" call=\d+ method=POST`, s.log.String())
	return s
}

// the_log_has_a_line_per_attempt checks the lines of the attempts of the scenario's own calls.
func (s *resilienceStage) the_log_has_a_line_per_attempt(lines ...string) *resilienceStage {
	var attempts []string
	for line := range strings.SplitSeq(strings.TrimSpace(s.log.String()), "\n") {
		if strings.Contains(line, `msg="superspace request"`) {
			attempts = append(attempts, line)
		}
	}
	s.require.GreaterOrEqual(len(attempts), len(lines), "the log's lines of attempts")

	// The lines before them are those of reading the target.
	for i, line := range attempts[len(attempts)-len(lines):] {
		s.assert.Contains(line, lines[i])
	}

	return s
}

func (s *resilienceStage) the_log_never_has_the_key() *resilienceStage {
	s.assert.NotContains(s.log.String(), fakesuperspace.APIKey)
	s.assert.NotContains(s.log.String(), "Authorization")
	return s
}
