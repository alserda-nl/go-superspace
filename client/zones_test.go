package client

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/alserda-nl/go-superspace/models"
)

// zonesFrom returns count zones that are not signed, numbered from first.
func zonesFrom(first, count int) []models.Zone {
	zones := make([]models.Zone, 0, count)
	for number := first; number < first+count; number++ {
		zones = append(zones, models.Zone{
			ID:         fmt.Sprintf("00000000-0000-4000-8000-%012d", number),
			DNSSECData: json.RawMessage("null"),
		})
	}

	return zones
}

func TestZonesList_FailsOnAPageWithoutANewZone(t *testing.T) {
	requests := 0
	client := newServerClient(t, func(w http.ResponseWriter, _ *http.Request) {
		requests++
		_ = json.NewEncoder(w).Encode(map[string]any{"dns_zones": zonesFrom(1, 100)})
	})

	zones, err := client.Zones.List(t.Context())

	assert.Nil(t, zones)
	assert.EqualError(t, err, "superspace: the API returned a page of zones with no new zone on it, so the list cannot be read whole")
	assert.Equal(t, 2, requests)
}

func TestZonesList_ReadsUntilThePageThatEndsTheList(t *testing.T) {
	cases := []struct {
		name string
		// size is how many zones the server gives a page.
		size             int
		zones            int
		expectedRequests int
	}{
		{
			name:             "no zones",
			size:             100,
			expectedRequests: 1,
		},
		{
			name:             "a server that gives 50 a page",
			size:             50,
			zones:            120,
			expectedRequests: 3,
		},
		{
			name:             "a first page of 60",
			size:             100,
			zones:            60,
			expectedRequests: 2,
		},
		{
			name:             "a first page of 49",
			size:             100,
			zones:            49,
			expectedRequests: 1,
		},
		{
			name:             "two whole pages",
			size:             100,
			zones:            200,
			expectedRequests: 3,
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			requests := 0
			all := zonesFrom(1, testCase.zones)
			client := newServerClient(t, func(w http.ResponseWriter, r *http.Request) {
				requests++
				page, _ := strconv.Atoi(r.URL.Query().Get("page"))
				from := min((page-1)*testCase.size, len(all))
				_ = json.NewEncoder(w).Encode(map[string]any{"dns_zones": all[from:min(from+testCase.size, len(all))]})
			})

			actual, err := client.Zones.List(t.Context())

			require.NoError(t, err)
			assert.Len(t, actual, testCase.zones)
			assert.Equal(t, testCase.expectedRequests, requests)
		})
	}
}

func TestZonesList_ReturnsAZoneOnce(t *testing.T) {
	var pages []string
	client := newServerClient(t, func(w http.ResponseWriter, r *http.Request) {
		pages = append(pages, r.URL.RawQuery)
		zones := zonesFrom(1, 100)
		if r.URL.Query().Get("page") == "2" {
			zones = zonesFrom(100, 2)
		}

		_ = json.NewEncoder(w).Encode(map[string]any{"dns_zones": zones})
	})

	zones, err := client.Zones.List(t.Context())

	require.NoError(t, err)
	assert.Equal(t, zonesFrom(1, 101), zones)
	assert.Equal(t, []string{"page=1&per_page=100", "page=2&per_page=100"}, pages)
}

func TestZonesList_FailsWhenALaterPageDoes(t *testing.T) {
	client := newServerClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("page") == "2" {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}

		_ = json.NewEncoder(w).Encode(map[string]any{"dns_zones": zonesFrom(1, 100)})
	}, WithMaxRetries(0))

	zones, err := client.Zones.List(t.Context())

	assert.Nil(t, zones, "a part of the list would read as the whole")
	assert.EqualError(t, err, "reading page 2 of the zones: superspace: GET /api/dns_zones: 500 Internal Server Error")
}

func TestZonesByName_TakesTheWholeName(t *testing.T) {
	cases := []struct {
		name       string
		asked      string
		expectedID string
		expected   string
	}{
		{
			name:       "a name as listed",
			asked:      "example.org",
			expectedID: "org",
		},
		{
			name:       "a name listed with a dot at its end, in other capitals",
			asked:      "Example.NET",
			expectedID: "net",
		},
		{
			name:       "a name asked for with a dot at its end",
			asked:      "example.org.",
			expectedID: "org",
		},
		{
			name:     "a name that only ends as a listed one does",
			asked:    "example.com",
			expected: `superspace: no zone with that name: "example.com", among the 5 zones the key reaches`,
		},
		{
			name:     "a name that two zones have",
			asked:    "twice.example.com",
			expected: `superspace: more than one zone with that name: "twice.example.com", with the IDs first and second`,
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			requests := 0
			client := newServerClient(t, func(w http.ResponseWriter, _ *http.Request) {
				requests++
				_, _ = io.WriteString(w, `{"dns_zones":[
					{"id":"other","name":"notexample.com","dnssec":false},
					{"id":"org","name":"example.org","dnssec":false},
					{"id":"net","name":"example.net.","dnssec":false},
					{"id":"first","name":"twice.example.com","dnssec":false},
					{"id":"second","name":"Twice.example.com","dnssec":false}
				]}`)
			})

			actual, err := client.Zones.ByName(t.Context(), testCase.asked)

			assert.Equal(t, 1, requests, "the list and nothing else")
			if testCase.expected != "" {
				assert.Nil(t, actual)
				assert.EqualError(t, err, testCase.expected)
				return
			}

			require.NoError(t, err)
			assert.Equal(t, testCase.expectedID, actual.ID)
		})
	}
}

func TestZonesByName_FailsWhenTheListDoes(t *testing.T) {
	client := newServerClient(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	})

	actual, err := client.Zones.ByName(t.Context(), "example.com")

	assert.Nil(t, actual)
	assert.ErrorIs(t, err, ErrUnauthorized)
}

func TestZoneByName_PicksTheOneZoneWithThatName(t *testing.T) {
	zones := []models.Zone{
		{ID: "org", Name: "example.org"},
		{ID: "first", Name: "twice.example.com"},
		{ID: "second", Name: "Twice.example.com."},
	}

	found, foundErr := ZoneByName(zones, "Example.ORG.")
	none, noneErr := ZoneByName(zones, "example.net")
	twice, twiceErr := ZoneByName(zones, "twice.example.com")

	require.NoError(t, foundErr)
	assert.Equal(t, &zones[0], found)
	assert.NotSame(t, &zones[0], found)
	assert.Nil(t, none)
	assert.ErrorIs(t, noneErr, ErrZoneNotFound)
	assert.EqualError(t, noneErr, `superspace: no zone with that name: "example.net", among the 3 zones the key reaches`)
	assert.Nil(t, twice)
	assert.ErrorIs(t, twiceErr, ErrAmbiguousZone)
	assert.EqualError(t, twiceErr, `superspace: more than one zone with that name: "twice.example.com", with the IDs first and second`)
}

// A zone as the API answers a create, a switch and a read with it: not signed, and signed.
const (
	zoneAnswer   = `{"dns_zone":{"id":"z","name":"example.org","dnssec":false,"dnssec_data":null,"nameservers":["ns1.example.net"],"records":[]}}`
	signedAnswer = `{"dns_zone":{"id":"z","name":"example.org","dnssec":true,"nameservers":["ns1.example.net"],"records":[],
		"dnssec_data":{"Enabled":true,"DsRecord":"example.org. 3600 IN DS 12345 13 2 0123ABCD","Digest":"0123ABCD",
		"DigestType":"SHA256 (2)","Algorithm":13,"PublicKey":"AAAA","KeyTag":12345,"Flags":257,"DsConfigured":false}}}`
)

func TestZonesCreate_SendsTheAccountAndTheName(t *testing.T) {
	var (
		got  *http.Request
		body []byte
	)
	client := newServerClient(t, func(w http.ResponseWriter, r *http.Request) {
		got = r
		body, _ = io.ReadAll(r.Body)
		_, _ = io.WriteString(w, zoneAnswer)
	})

	actual, err := client.Zones.Create(t.Context(), "account-1", "example.org")

	require.NoError(t, err)
	assert.Equal(t, http.MethodPost, got.Method)
	assert.Equal(t, "/api/dns_zones", got.URL.Path)
	assert.Equal(t, []string{"account-1"}, got.Header.Values("X-Auth-Account"))
	assert.JSONEq(t, `{"dns_zone":{"name":"example.org"}}`, string(body))
	assert.Equal(t, "example.org", actual.Name)
	assert.Empty(t, actual.Records)
}

func TestZonesCreate_RefusesAnAccountIDItCannotSend(t *testing.T) {
	tests := []struct {
		name      string
		accountID string
	}{
		{
			name:      "an empty ID",
			accountID: "",
		},
		{
			name:      "only spaces",
			accountID: "  ",
		},
		{
			name:      "a line break at its end",
			accountID: "account-1\n",
		},
		{
			name:      "a tab inside it",
			accountID: "account\t1",
		},
		{
			name:      "a space at its end",
			accountID: "account-1 ",
		},
		{
			name:      "a control character that is no white space",
			accountID: "account-1\x00",
		},
		{
			name:      "a no-break space at its end",
			accountID: "account-1\u00a0",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			requests := 0
			client := newServerClient(t, func(http.ResponseWriter, *http.Request) {
				requests++
			})

			zone, err := client.Zones.Create(t.Context(), tt.accountID, "example.org")

			assert.Nil(t, zone)
			require.ErrorIs(t, err, ErrInvalidArgument)
			assert.NotErrorIs(t, err, ErrMaybeStored)
			assert.EqualError(t, err, fmt.Sprintf("creating the zone \"example.org\" in the account %q: superspace: invalid argument: the account ID is empty, or holds white space or a control character, such as a line break at its end", tt.accountID))
			assert.Zero(t, requests)
		})
	}
}

func TestZonesCreate_A401NamesTheAccount(t *testing.T) {
	client := newServerClient(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, "HTTP Token: Access denied.")
	})

	_, zoneErr := client.Zones.Create(t.Context(), "account-1", "example.org")
	_, recordErr := client.Records.Create(t.Context(), "z", models.RecordCreate{Name: "www", Value: "192.0.2.1"})

	require.ErrorIs(t, zoneErr, ErrUnauthorized)
	assert.Contains(t, zoneErr.Error(), "the API answers this way too for an account ID it does not know")
	require.ErrorIs(t, recordErr, ErrUnauthorized)
	assert.NotContains(t, recordErr.Error(), "account")
}

func TestZonesCreate_AFailureNamesTheZoneAndTheAccount(t *testing.T) {
	client := newServerClient(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnprocessableEntity)
		_, _ = io.WriteString(w, `{"errors":["Name is already in use"],"code":"invalid_zone"}`)
	})

	_, err := client.Zones.Create(t.Context(), "account-1", "example.org")

	var apiErr *APIError
	require.ErrorAs(t, err, &apiErr)
	assert.Equal(t, "invalid_zone", apiErr.Code)
	assert.EqualError(t, err, `creating the zone "example.org" in the account "account-1": superspace: POST /api/dns_zones: 422 Unprocessable Entity: Name is already in use (invalid_zone)`)
}

func TestZonesCreate_AFailureDoesNotShowAKeySentAsTheAccountOrTheName(t *testing.T) {
	client := newServerClient(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	})

	_, err := client.Zones.Create(t.Context(), testKey, testKey)

	require.ErrorIs(t, err, ErrUnauthorized)
	assert.NotContains(t, err.Error(), testKey)
}

func TestZonesCreate_IsSentOnceAfterA5xx(t *testing.T) {
	requests := 0
	client := newServerClient(t, func(w http.ResponseWriter, _ *http.Request) {
		requests++
		w.WriteHeader(http.StatusInternalServerError)
	}, WithRetryWait(0))

	_, err := client.Zones.Create(t.Context(), "account-1", "example.org")

	require.ErrorIs(t, err, ErrMaybeStored)
	assert.Equal(t, 1, requests)
}

func TestZonesCreate_SendsTheAccountAgainAfterA429(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		next := &recordingTransport{responses: []*http.Response{
			refusal(),
			stubResponse(http.StatusOK, http.Header{"Content-Type": {"application/json"}}, zoneAnswer),
		}}
		client := newStubbedClient(t, next)

		_, err := client.Zones.Create(t.Context(), "account-1", "example.org")

		require.NoError(t, err)
		require.Len(t, next.requests, 2)
		for _, sent := range next.requests {
			assert.Equal(t, []string{"account-1"}, sent.Header.Values("X-Auth-Account"))
		}
		assert.Equal(t, slices.Repeat([]string{`{"dns_zone":{"name":"example.org"}}`}, 2), next.bodies)
	})
}

func TestZones_OnlyACreateSendsTheAccount(t *testing.T) {
	const recordAnswer = `{"dns_record":{"id":"r","record_type":0,"name":"www","value":"192.0.2.1","ttl":300,"site":null}}`

	var withAccount []string
	client := newServerClient(t, func(w http.ResponseWriter, r *http.Request) {
		if len(r.Header.Values("X-Auth-Account")) > 0 {
			withAccount = append(withAccount, fmt.Sprintf("%s %s", r.Method, r.URL.Path))
		}

		records := strings.Contains(r.URL.Path, "/records")
		switch {
		case r.Method == http.MethodDelete, r.Method == http.MethodPatch && records:
			w.WriteHeader(http.StatusAccepted)
		case records:
			_, _ = io.WriteString(w, recordAnswer)
		case r.URL.Path == "/api/dns_zones":
			_, _ = io.WriteString(w, `{"dns_zones":[]}`)
		default:
			_, _ = io.WriteString(w, zoneAnswer)
		}
	})
	ttl := 600

	_, listErr := client.Zones.List(t.Context())
	_, getErr := client.Zones.Get(t.Context(), "z")
	_, switchErr := client.Zones.SetDNSSEC(t.Context(), "z", false)
	deleteErr := client.Zones.Delete(t.Context(), "z")
	_, recordErr := client.Records.Get(t.Context(), "z", "r")
	_, createErr := client.Records.Create(t.Context(), "z", models.RecordCreate{Name: "www", Value: "192.0.2.1"})
	updateErr := client.Records.Update(t.Context(), "z", "r", models.RecordUpdate{TTL: &ttl})
	removeErr := client.Records.Delete(t.Context(), "z", "r")

	for _, err := range []error{listErr, getErr, switchErr, deleteErr, recordErr, createErr, updateErr, removeErr} {
		require.NoError(t, err)
	}
	assert.Empty(t, withAccount)
}

func TestZonesSetDNSSEC_SendsTheSwitch(t *testing.T) {
	tests := []struct {
		name        string
		on          bool
		answer      string
		expected    string
		expectedKey bool
	}{
		{
			name:        "on",
			on:          true,
			answer:      signedAnswer,
			expected:    `{"dns_zone":{"dnssec":true}}`,
			expectedKey: true,
		},
		{
			name:     "on, answered without a key that can be read",
			on:       true,
			answer:   `{"dns_zone":{"id":"z","dnssec":true,"dnssec_data":null,"records":[]}}`,
			expected: `{"dns_zone":{"dnssec":true}}`,
		},
		{
			name:     "off",
			on:       false,
			answer:   zoneAnswer,
			expected: `{"dns_zone":{"dnssec":false}}`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var (
				got  *http.Request
				body []byte
			)
			client := newServerClient(t, func(w http.ResponseWriter, r *http.Request) {
				got = r
				body, _ = io.ReadAll(r.Body)
				_, _ = io.WriteString(w, tt.answer)
			})

			actual, err := client.Zones.SetDNSSEC(t.Context(), "z", tt.on)

			require.NoError(t, err)
			assert.Equal(t, http.MethodPatch, got.Method)
			assert.Equal(t, "/api/dns_zones/z", got.URL.Path)
			assert.JSONEq(t, tt.expected, string(body))
			assert.Equal(t, tt.on, actual.DNSSEC)
			assert.Equal(t, tt.expectedKey, actual.DNSSECKey() != nil)
		})
	}
}

func TestZonesSetDNSSEC_FailsWhenTheAnswerDoesNotShowTheSwitch(t *testing.T) {
	tests := []struct {
		name     string
		on       bool
		answer   string
		expected string
	}{
		{
			name:     "an answer without dnssec, which would read as a zone that is not signed",
			on:       false,
			answer:   `{"dns_zone":{"id":"z","records":[]}}`,
			expected: `switching DNSSEC off: superspace: PATCH /api/dns_zones/z: the dns_zone of the 200 answer (application/json) holds no dnssec: {"id":"z","records":[]}; the API may have carried this out`,
		},
		{
			name:     "on, answered with a zone that is not signed",
			on:       true,
			answer:   zoneAnswer,
			expected: "switching DNSSEC on: superspace: PATCH /api/dns_zones/z: the 200 answer (application/json) shows the zone with dnssec false; the API may have carried this out",
		},
		{
			name:     "off, answered with a zone that is signed",
			on:       false,
			answer:   signedAnswer,
			expected: "switching DNSSEC off: superspace: PATCH /api/dns_zones/z: the 200 answer (application/json) shows the zone with dnssec true; the API may have carried this out",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := newServerClient(t, func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, tt.answer)
			})

			zone, err := client.Zones.SetDNSSEC(t.Context(), "z", tt.on)

			assert.Nil(t, zone)
			assert.EqualError(t, err, tt.expected)
		})
	}
}

func TestZonesSetDNSSEC_AFailureSaysWhichWayItSwitched(t *testing.T) {
	tests := []struct {
		name             string
		on               bool
		status           int
		expectedNotFound bool
		expected         string
	}{
		{
			name:             "an ID no zone has",
			on:               true,
			status:           http.StatusNotFound,
			expectedNotFound: true,
			expected:         "switching DNSSEC on: superspace: PATCH /api/dns_zones/z: 404 Not Found",
		},
		{
			name:     "a 500 to every attempt",
			on:       false,
			status:   http.StatusInternalServerError,
			expected: "switching DNSSEC off: superspace: PATCH /api/dns_zones/z: 500 Internal Server Error",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := newServerClient(t, func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tt.status)
			}, WithRetryWait(0))

			_, err := client.Zones.SetDNSSEC(t.Context(), "z", tt.on)

			require.ErrorContains(t, err, tt.expected)
			assert.Equal(t, tt.expectedNotFound, errors.Is(err, ErrNotFound))
		})
	}
}

func TestZonesDelete_ARefusalCarriesTheAPIsText(t *testing.T) {
	client := newServerClient(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnprocessableEntity)
		_, _ = io.WriteString(w, `{"errors":["Unable to delete, has linked sites."]}`)
	})

	err := client.Zones.Delete(t.Context(), "z")

	var apiErr *APIError
	require.ErrorAs(t, err, &apiErr)
	assert.Equal(t, http.StatusUnprocessableEntity, apiErr.StatusCode)
	assert.Equal(t, []string{"Unable to delete, has linked sites."}, apiErr.Messages)
	assert.Empty(t, apiErr.Code)
}

func TestZonesDelete_FailsOnASuccessThatIsNoJSON(t *testing.T) {
	client := newServerClient(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = io.WriteString(w, "<html>sign in</html>")
	})

	err := client.Zones.Delete(t.Context(), "z")

	require.EqualError(t, err, "superspace: DELETE /api/dns_zones/z: the 200 answer (text/html) is not JSON: <html>sign in</html>; the API may have carried this out")
}

func TestZonesDelete_RemovesTheZone(t *testing.T) {
	tests := []struct {
		name string
		// statuses are the answers in turn, the last one again once they run out.
		statuses         []int
		expectedErr      error
		expectedText     string
		expectedRequests int
	}{
		{
			name:             "a 202 with an empty body",
			statuses:         []int{http.StatusAccepted},
			expectedRequests: 1,
		},
		{
			name:             "an ID no zone has",
			statuses:         []int{http.StatusNotFound},
			expectedErr:      ErrNotFound,
			expectedRequests: 1,
		},
		{
			name:             "a 404 after a 500",
			statuses:         []int{http.StatusInternalServerError, http.StatusNotFound},
			expectedErr:      ErrNotFound,
			expectedText:     "; an earlier attempt may have removed it",
			expectedRequests: 2,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got []string
			client := newServerClient(t, func(w http.ResponseWriter, r *http.Request) {
				got = append(got, fmt.Sprintf("%s %s", r.Method, r.URL.Path))
				w.WriteHeader(tt.statuses[min(len(got), len(tt.statuses))-1])
			}, WithRetryWait(0))

			err := client.Zones.Delete(t.Context(), "z")

			require.ErrorIs(t, err, tt.expectedErr)
			if tt.expectedText != "" {
				assert.Contains(t, err.Error(), tt.expectedText)
			}
			assert.Equal(t, slices.Repeat([]string{"DELETE /api/dns_zones/z"}, tt.expectedRequests), got)
		})
	}
}
