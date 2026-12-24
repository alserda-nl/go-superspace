package e2e

import (
	"fmt"
	"net/http"
	"testing"
)

func TestErrors_TheAPIRefusesAsTheClientExpects(t *testing.T) {
	// A wrong key through the client; an unknown path and a body without its wrapper as the API answers them.
	_, when, then := newResilienceStage(t)

	// The key is wrong.
	when.the_zones_are_listed_with_a_wrong_key()

	then.the_key_is_refused()

	// The path does not exist.
	when.an_unknown_path_is_asked_for()

	then.the_answer_is_a_json_refusal_with_status(http.StatusNotFound)

	// The fields are not inside dns_record.
	when.a_record_is_sent_without_its_wrapper()

	then.the_answer_is_a_json_refusal_with_status(http.StatusBadRequest)
}

func TestResilience_ACreateIsSentAgainAfterA429(t *testing.T) {
	// A 429 is taken as a refusal, so a POST goes again.
	skipUnlessFake(t)
	given, when, then := newResilienceStage(t)

	given.the_api_answers_with_status_n_times(http.StatusTooManyRequests, 1)

	when.a_record_is_created()

	then.the_call_succeeds().
		and().both_had_one_body().
		and().the_log_warns_of_the_wait().
		and().the_zone_holds_n_records_of_the_run(1)
}

func TestResilience_AReadIsSentAgainAfterA5xx(t *testing.T) {
	// Two 503s, fewer than the client tries again by default.
	skipUnlessFake(t)
	given, when, then := newResilienceStage(t)

	given.the_api_answers_with_status_n_times(http.StatusServiceUnavailable, 2)

	when.the_zone_is_read()

	then.the_call_succeeds().
		and().the_api_got_n_requests(http.MethodGet, 3)
}

func TestResilience_ACreateIsNotSentAgainAfterA5xx(t *testing.T) {
	// The API can have stored the record before it answered.
	skipUnlessFake(t)
	given, when, then := newResilienceStage(t)

	given.the_api_answers_with_status_n_times(http.StatusServiceUnavailable, 1)

	when.a_record_is_created()

	then.the_call_fails_with_status(http.StatusServiceUnavailable).
		and().the_api_got_n_requests(http.MethodPost, 1).
		and().the_zone_holds_n_records_of_the_run(0)
}

func TestResilience_ACreateAnswered5xxAfterItWasStoredIsNotSentAgain(t *testing.T) {
	// A second POST would put the record in the zone twice.
	skipUnlessFake(t)
	given, when, then := newResilienceStage(t)

	given.the_api_fails_with_status_after_the_write(http.StatusServiceUnavailable)

	when.a_record_is_created()

	then.the_call_fails_with_status(http.StatusServiceUnavailable).
		and().the_api_got_n_requests(http.MethodPost, 1).
		and().the_zone_holds_n_records_of_the_run(1)
}

func TestResilience_ADeleteAnswered5xxAfterItWentThroughIsNotFound(t *testing.T) {
	// The delete is sent again and finds the record it removed gone.
	skipUnlessFake(t)
	given, when, then := newRecordsStage(t)

	given.a_record(given.address("www")).
		and().the_api_answers_503_after_the_next_write_went_through()

	when.it_is_deleted()

	then.the_delete_is_not_found().
		and().the_zone_holds_n_records_of_the_run(0)
}

func TestLogging_ALinePerAttemptAndNeverTheKey(t *testing.T) {
	// The log names the method, the path, the status and the attempt.
	skipUnlessFake(t)
	given, when, then := newResilienceStage(t)

	given.the_api_answers_with_status_n_times(http.StatusServiceUnavailable, 1)

	when.the_zone_is_read()

	const attemptLine = "method=GET path=/api/dns_zones/%s attempt=%d"
	zoneID := given.target.zone.ID
	then.the_log_has_a_line_per_attempt(fmt.Sprintf(attemptLine, zoneID, 1), fmt.Sprintf(attemptLine, zoneID, 2)).
		and().the_log_has_a_line_per_attempt("status=503", "status=200").
		and().the_log_never_has_the_key()
}
