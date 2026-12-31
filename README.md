# go-superspace

Go client for the DNS API of [Superspace](https://superspace.nl), a hosting platform. It reads, creates and deletes zones, switches their DNSSEC, and creates, reads, changes and deletes their records. Its runtime code depends on the Go standard library only. The module is not made or supported by Superspace; the API is described in [its documentation](https://docs.superspace.nl/en/api/dns).

The module also ships `fakesuperspace`, an in-memory Superspace DNS API for tests, and `cases`, a table of requests with the answers the API gives them.

## Install

```sh
go get github.com/alserda-nl/go-superspace
```

It needs the Go version that `go.mod` names, or a newer one.

## An API key

- A key is made in Superspace's dashboard, under My Settings, Developer, API keys; its value is shown once ([documentation](https://docs.superspace.nl/en/api/api-keys)).
- By the API's documentation a key reaches every zone its user reaches, and can be limited to a list of IP addresses. There is no key for one zone and none that only reads, so keep it as you would a password.
- By the API's documentation a user needs the edit permission on an account to make a zone in it, write the records of its zones and switch their DNSSEC, and the delete permission to delete a zone. The key of a user without that permission gets a 403.
- The client sends the key as a bearer token, to the endpoint's scheme and host only.

## Usage

```go
package main

import (
	"context"
	"errors"
	"log"
	"os"

	"github.com/alserda-nl/go-superspace/client"
	"github.com/alserda-nl/go-superspace/models"
)

func main() {
	ctx := context.Background()

	apiClient, err := client.New(os.Getenv("SUPERSPACE_API_KEY"))
	if err != nil {
		log.Fatal(err)
	}

	zone, err := apiClient.Zones.ByName(ctx, "example.com")
	if err != nil {
		log.Fatal(err)
	}

	record, err := apiClient.Records.Create(ctx, zone.ID, models.RecordCreate{
		Type:  models.TypeA,
		Name:  "www",
		Value: "192.0.2.1",
		TTL:   300,
	})
	if err != nil {
		log.Fatal(err)
	}

	ttl := 600
	err = apiClient.Records.Update(ctx, zone.ID, record.ID, models.RecordUpdate{TTL: &ttl})
	if errors.Is(err, client.ErrNotFound) {
		log.Printf("the record %s is gone", record.ID)
	} else if err != nil {
		log.Fatal(err)
	}
}
```

The calls are `Zones.List`, `Zones.ByName`, `Zones.Get` (the zone with its records and name servers), `Zones.Create`, `Zones.SetDNSSEC`, `Zones.Delete`, `Records.Get`, `Records.Create`, `Records.Update` and `Records.Delete`. Records of the types A, AAAA, CNAME, TXT, MX, SRV, CAA, NS, SVCB, HTTPS and TLSA can be created; `models.CreatableTypes` returns them.

- `Zones.List` reads the list once; `client.ZoneByName` picks a zone from it, so several names need one read.
- `Zones.ByName` reads the whole list on every call and returns the list's entry, without records and name servers.
- `Records.Create` adds a record also when the zone holds an equal one.

## Zones and DNSSEC

```go
// A new zone goes in an account, and every zone carries the ID of its account.
existing, err := apiClient.Zones.ByName(ctx, "example.com")
if err != nil {
	log.Fatal(err)
}

zone, err := apiClient.Zones.Create(ctx, existing.Account.ID, "example.org")
if err != nil {
	log.Fatal(err)
}
log.Printf("%s is served by %v", zone.Name, zone.Nameservers)
```

```go
zone, err := apiClient.Zones.ByName(ctx, "example.com")
if err != nil {
	log.Fatal(err)
}

signed, err := apiClient.Zones.SetDNSSEC(ctx, zone.ID, true)
if err != nil {
	log.Fatal(err)
}

key := signed.DNSSECKey()
if key == nil {
	log.Fatalf("the zone is signed, but its key could not be read: %s", signed.DNSSECData)
}
log.Printf("the DS record for the registry: %s", key.DSRecord)
```

- **A create needs the ID of the account** the zone goes in: the `Account.ID` of a zone that account holds. The client has no call for accounts. For an account without a zone, the API's documentation describes a [list of accounts](https://docs.superspace.nl/en/api/accounts) with the ID of each. The API answers an account ID it does not know with a 401, as it answers a wrong key.
- **The API makes a zone for a registrable name only,** such as `example.org`, and stores the name in lower case. A name below one, such as `www.example.org`, and a name with a dot at its end are refused with the code `invalid_zone`. A name that has a zone already is refused with that code too; the message, such as `Name is already in use`, says which of them it is. A `.nl` name that nobody registered gets a zone too.
- **An empty `Nameservers` is no error to the client.** Look at the list before the name servers go to a registrar, and read the zone again with `Zones.Get` when it is empty.
- **Signing a zone is half of DNSSEC.** A signed zone validates only once the registry holds the DS record of its key. The domain's registrar puts it there, not this client: `Zone.DNSSECKey` returns the key with that record, to hand over once the zone's name servers answer with the key. A zone gets a new key each time it is signed, so the registry's record is for one signing: after a switch off and on, or a delete and a create, it has to be replaced.
- **Unsigning a zone, or deleting it, while a resolver can still get or remember its DS record makes the name fail** for validating resolvers. The registry gives the record out until it drops it, and a resolver remembers it for its TTL after that, so the name stays up only when the record is gone from the registry and its TTL has passed since. `Zones.SetDNSSEC` and `Zones.Delete` do not look at the registry.
- **`Zones.Delete(ctx, zone.ID)` deletes the zone with every record in it, and the name stops resolving.** The API does not ask whether the zone still holds records, and the client cannot bring a zone back: keep what `Zones.Get` returns when you may need the records again. By its documentation the API refuses a zone that still has a site or a domain linked to it, or a redirect, with a 422 and the message `Unable to delete, has linked sites.` or `Unable to delete, has redirects.`
- **`Zone.DNSSECKey` returns the whole key or nil.** It is nil for a zone that is not signed, and also when a field of the API's key is missing, empty or in another form, so that half a key is never passed on. `Zone.DNSSEC` says whether the zone is signed, and `Zone.DNSSECData` holds the key as the API sent it. The `DsConfigured` in it does not say whether the registry holds the DS record.

## Options

```go
client.New(key,
	client.WithEndpoint("https://control.superspace.nl/api"), // default shown
	client.WithHTTPClient(customHTTPClient),
	client.WithLogger(logger),                                // off by default
	client.WithMaxRetries(3),                                 // default shown
	client.WithRetryWait(200*time.Millisecond),               // default shown
	client.WithRateLimitTimeout(11*time.Minute),              // default shown
)
```

### When the API refuses a request for now (a 429)

- The client waits and sends the refused request again, a create too. The wait grows with every 429 in a row, up to a cap, and follows a longer `Retry-After`; one that asks for more than is left of the time below returns the 429.
- While it waits, the client's other requests wait with it, so one refusal does not become many.
- `WithRateLimitTimeout` bounds the waits while the API answers nothing but 429: once they add up to it, the call fails with the 429, and so does each later call that gets one. It bounds the waits, not the attempts; a call's context bounds the whole call and ends a wait.
- The waits are added up from zero again when the API answers something else, or that long after the last refused attempt the client waited for.
- The default outlasts the 10 minutes in which the API's documentation counts its limit of 600 requests. `WithRateLimitTimeout(0)` returns the first 429 at once.
- By the API's documentation it also limits how many zones are made in an hour, not counting zones of names registered with Superspace, and answers a create over that limit with a 429 as well. The default does not outlast that hour, and the client's other requests wait along: for many zone creates, use a client of its own with a short `WithRateLimitTimeout`.

### When the API fails (a 500, 502, 503 or 504)

- A read, a change and a delete are sent again, at most `WithMaxRetries` times. The wait starts at `WithRetryWait` and doubles up to a cap; a `Retry-After` can lengthen it, and one that asks for more than the client waits returns the answer at once.
- A create is not sent again, since the API may have stored the record or made the zone. Its error then matches `client.ErrMaybeStored`: read the zone, or for a new zone the list of zones, before creating it again.
- A change or a delete that fails this way may have been carried out. A delete that was, and is sent again, can end in `client.ErrNotFound`.
- `WithMaxRetries(0)` turns off every retry, the one after a 429 included.
- The client does not send a request again after a connection error. Go's own transport can resend a read when a kept connection has closed.
- Every attempt has a time limit of its own, from sending it to the end of its answer.

### Logging

`WithLogger` gets a line per attempt: the call's number, the method, the path, the attempt's number, the duration, and the status or the error. A line never holds a header or a body.

- Debug: an attempt that got an answer other than a 429 or a 5xx, or got a 501.
- Warn: an attempt without an answer, with a 429 or with a 5xx other than 501; a wait before another attempt; a call that waits behind another call's 429; a give-up; an answer whose body could not be read whole.

### Your own http.Client

`WithHTTPClient` sends through a copy of your `http.Client`, with its transport as you set it up.

- A `Timeout` on that client also cuts a wait after a 429.
- Its `CheckRedirect` is asked after the client's own two checks and then decides alone.
- Without a transport of your own the client sends through a copy of Go's default transport that checks an idle HTTP/2 connection with a ping.

## Errors

Every answer that is no success, a status of 300 or above, comes back as a `*client.APIError` with the method, the path, the status, the API's messages and code, and the number of attempts. A 200 without what the call needs, such as a zone's ID, its records or its `dnssec`, is an error too. So is a switch of DNSSEC whose answer does not show the zone as asked. A record in an answer that lacks its ID, its type, its name, its value, its TTL or its `site` is an error as well: the API has no version, so a renamed field has to fail and not read as something else.

A redirect is followed only to the endpoint's scheme and host, and only when it keeps the method: after a 301, 302 or 303 Go would send a POST, PATCH or DELETE on as a GET, and the key goes to no other host. A redirect the client does not follow is a `*client.APIError` too, with the redirect's status and the reason.

| Match with `errors.Is` | When |
|---|---|
| `client.ErrNotFound` | a 404 with an empty body: the API does not know the ID or, by its documentation, the key cannot reach it. A 404 with a body, from an unknown path or a proxy, does not match |
| `client.ErrUnauthorized` | a 401. A zone create gets one too for an account ID the API does not know |
| `client.ErrMaybeStored` | a create failed after its request left and was not refused with a 4xx or a 501: the API may have stored the record or made the zone |
| `client.ErrZoneNotFound`, `client.ErrAmbiguousZone` | `Zones.ByName` or `client.ZoneByName` found no zone, or more than one |
| `client.ErrInvalidArgument` | a call with a zone or record ID that is empty, `.` or `..`, or holds `/` or `\`, or a zone create with an account ID that is empty, or holds white space or a control character; nothing is sent |
| `client.ErrInvalidConfig` | `client.New` got a key or an option it cannot use, such as an empty key or an `http` endpoint on another machine |

## Comparing names and values

The API can return a name or a value in another form than the one sent: it cuts the zone's name from a record's name and the dot after a host name, and adds a dot to the target of an SVCB or HTTPS value. Package `normalize` gives the form to send and says whether two names, values or records mean the same.

```go
name, err := normalize.Name("example.com", "WWW.Example.com.") // "www"
same := normalize.SameName("example.com", "@", "example.com")   // true
full := normalize.FQDN("example.com", "www")                    // "www.example.com"
equal := normalize.SameRecord("example.com", wanted, actual)     // TTLs are not compared
```

The API also drops quotes around a TXT value and white space at its ends, and puts the priority in front of an SVCB or HTTPS value sent without its number. `normalize.Value` leaves such a value as it is, and `SameValue` counts it as different from what the API stored. A TLSA value comes back in lower case with single spaces, which `SameValue` counts as the same.

## Testing against the fake

```go
func TestSomething(t *testing.T) {
	fake := fakesuperspace.New(t)
	zone := fake.SeedZone("example.com")

	apiClient, err := client.New(fakesuperspace.APIKey, client.WithEndpoint(fake.Endpoint()))
	// ...
}
```

The fake keeps zones and records in memory and stops when the test ends. `SeedRecord` stores a record as given, `FailNext` and `FailNextAfterWrite` answer the next requests with a status, and `Requests` returns what the fake received.

`fakesuperspace.AccountID` is the ID of the fake's one account, for `Zones.Create`. Where the API knows which extensions exist, the fake creates a zone for a name of two labels of letters, digits and hyphens, whatever its extension, except `.example`, `.invalid`, `.localhost` and `.test`. `SeedZone` checks no name, so it makes a zone for any other name, such as `example.co.uk`.

Sign a zone with `Zones.SetDNSSEC`: it gets a made-up key, and a new one each time it goes from unsigned to signed. As at the API, a zone can be signed straight after its create, and a signed zone is deleted like any other. A zone that holds a record with a `Site`, or one locked with `LockForRedirect`, refuses its delete, and a new zone has its name servers at once.

## Testing against a test zone

The tests in `tests/` read as given, when, then: a `<subject>_test.go` holds the scenarios and its `<subject>_stage_test.go` the steps.

The end-to-end tests in `tests/` run against the fake. `make test-zone` runs them against the real API, in one zone:

- `SUPERSPACE_API_KEY` holds an API key that can write in the zone.
- `SUPERSPACE_TEST_ZONE` holds the zone's name.
- The zone holds a TXT record named `_superspace-test-zone` with the zone's name as its value.
- The target sets `SUPERSPACE_REAL_API=1`; without that switch the tests use the fake, whatever else is set.

By the API's documentation a key reaches every zone its user reaches, so the marker record is what keeps the tests out of other zones. The first line of a run's output names the API and the zone it uses.

- Every record the tests make has the run's label in its name or its value, such as `t-0a1b2c`, new for every run.
- They never change or delete a record that was in the zone before they started, and check at the end of each test that the zone holds what it held before.
- They refuse to start in a zone that holds records with such a label. After a run that was cut off, delete those records first.
- Outside the machine they run on, the tests only read the real API, and write records of the test zone: everything `tests/` sends passes a transport that refuses any other request, so no test makes, signs or deletes a zone there. The scenarios for those three calls run against the fake only.
- A run can use up the API's request limit, so leave time between two runs.

## Development

```sh
make install-golangci  # the golangci-lint version the Makefile names
make lint
make test              # every test, with the race detector
make cover             # every test, and how much of the code they cover
```

## Versioning

Releases follow [semantic versioning](https://semver.org). A merge to `main` is tagged and released once lint and the tests pass; merges that land close together can share a version. The title of the merged commit picks the bump: `feat` releases a minor version, and any other [Conventional Commits](https://www.conventionalcommits.org) type, or none, a patch. Until v1.0.0, a minor release may break the API. The [release notes](https://github.com/alserda-nl/go-superspace/releases) list a release's commits by type, without its `chore` commits and those without a type.

## Contributing

Issues and pull requests are welcome. Run `make lint` and `make cover` before opening one. Title the pull request as a [Conventional Commit](https://www.conventionalcommits.org): `main` takes squash merges only, and the maintainers merge each pull request under its title, which picks the next version. A change that breaks the API is titled `feat`, without a `!` after the type, which the release does not read.

## License

MIT
