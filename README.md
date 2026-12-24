# go-superspace

Go client for the DNS API of Superspace, a hosting platform. It reads zones and creates, reads, changes and deletes their records. Its runtime code depends on the Go standard library only.

The module also ships `fakesuperspace`, an in-memory Superspace DNS API for tests, and `cases`, a table of requests with the answers the API gives them.

## Install

```sh
go get github.com/alserda-nl/go-superspace
```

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

The calls are `Zones.List`, `Zones.ByName`, `Zones.Get` (the zone with its records and name servers), `Records.Get`, `Records.Create`, `Records.Update` and `Records.Delete`.

- `Zones.ByName` reads the whole list on every call and returns the list's entry, without records. With several names, call `Zones.List` once.
- `Records.Create` adds a record also when the zone holds an equal one.
- The key travels as a bearer token, to the endpoint's scheme and host only. An API key reaches every zone its user reaches, so keep it as you would a password.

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

After a 429 the client tries the refused request again, a POST too: after 1 second, doubled up to a minute, plus or minus 20 percent, or after a longer `Retry-After`, with up to 20 percent on top. The client's other requests wait until it gets another answer than a 429; at most one that was about to be sent goes first.

Once these waits add up to 11 minutes, with nothing but 429s between them, the client gives up: that call fails with the 429, and so does each later one that gets a 429, until the API answers something else or 11 minutes have passed since the last request the client waited for. A 429 whose `Retry-After` asks for more than the time that is left is not waited for: it comes back once no other refused request is being waited for. The 11 minutes outlast the 10 minutes in which the API's documentation counts its limit of 600 requests. `WithRateLimitTimeout` sets another time, or 0 to get the first 429 back at once. A call's context ends its wait.

An answer of 500, 502, 503 or 504 is tried again at most 3 times, after 200 milliseconds doubled up to 5 seconds, plus or minus 20 percent, or after a longer `Retry-After` of up to a minute, with up to 20 percent on top; one that asks for more returns the answer at once. `WithMaxRetries(0)` turns off every retry, the one after a 429 included.

- A POST is not tried again after one of these, as the API may have stored the record: read the zone before creating it again. The error of a create says so whenever that can be: after a 5xx other than 501, no answer, a redirect, or a success the client cannot read.
- A change or a delete that fails with a 5xx or without an answer may have gone through. When a delete did and is tried again, it can end in `client.ErrNotFound`.
- The client does not try a connection error again. Go's own transport can resend a read when a kept connection has closed.
- One attempt may take a minute, from sending it to the end of its answer.

The logger gets one line per attempt with the call's number, the method, the path, the attempt's number, the duration and the status. A wait before another attempt logs one line at warn level, after a 429 with how much of the time is used and left. So does a give-up, when the API asks for a longer wait than the client makes or the time for 429s is used up, and an answer whose body is cut off after a minute. A line never holds a header or a body. An attempt that got no answer, a 429 or a 5xx other than 501 logs at warn level, every other one at debug level.

`WithHTTPClient` sends through a copy of your `http.Client`, with its transport as you set it up. A `Timeout` on that client also cuts a wait after a 429. Its `CheckRedirect` is asked after the client's own two checks and then decides alone, without Go's stop after 10 redirects. Without a transport of your own the client sends through a copy of Go's default transport that checks an HTTP/2 connection with a ping after 15 seconds of silence.

## Errors

Every answer that is no success, a status of 300 or above, comes back as a `*client.APIError` with the method, the path, the status, the API's messages and code, and the number of attempts. A 200 without what the call needs, such as a record's ID or a zone's records, is an error too.

A redirect is followed only to the endpoint's scheme and host, and only when it keeps the method: after a 301, 302 or 303 Go would send a POST, PATCH or DELETE on as a GET, and the key goes to no other host. A redirect the client does not follow is a `*client.APIError` too, with the redirect's status and the reason.

| Match with `errors.Is` | When |
|---|---|
| `client.ErrNotFound` | a 404 with an empty body: the API does not know the ID. A 404 with a body, from an unknown path or a proxy, does not match |
| `client.ErrUnauthorized` | a 401 |
| `client.ErrZoneNotFound`, `client.ErrAmbiguousZone` | `Zones.ByName` found no zone, or more than one |
| `client.ErrInvalidArgument` | a call with a zone or record ID that is empty, `.` or `..`; nothing is sent |
| `client.ErrInvalidConfig` | `client.New` got a key or an option it cannot use, such as an empty key or an `http` endpoint on another machine |

## Comparing names and values

The API can return a name or a value in another form than the one sent. Package `normalize` gives the form to send and compares what comes back.

```go
name, err := normalize.Name("example.com", "WWW.Example.com.") // "www"
same := normalize.SameName("example.com", "@", "example.com")   // true
full := normalize.FQDN("example.com", "www")                    // "www.example.com"
equal := normalize.SameRecord("example.com", wanted, actual)     // TTLs are not compared
```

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

## Testing against a test zone

The end-to-end tests in `tests/` run against the fake. `make test-zone` runs them against the real API, in one zone:

- `SUPERSPACE_API_KEY` holds an API key that can write in the zone.
- `SUPERSPACE_TEST_ZONE` holds the zone's name.
- The zone holds a TXT record named `_superspace-test-zone` with the zone's name as its value.
- The target sets `SUPERSPACE_REAL_API=1`; without that switch the tests use the fake, whatever else is set.

An API key reaches every zone its user reaches, so the marker record is what keeps the tests out of other zones. The first line of a run's output names the API and the zone it uses.

- Every record the tests make has the run's label in its name or its value, such as `t-0a1b2c`, new for every run.
- They never change or delete a record that was in the zone before they started, and check at the end of each test that the zone holds what it held before.
- They refuse to start in a zone that holds records with such a label. After a run that was cut off, delete those records first.
- A run uses most of the 600 requests in 10 minutes that the API's documentation allows.

## Development

```sh
make lint   # golangci-lint, the version pinned in the Makefile
make test   # every test, with the race detector
make cover  # every test, and how much of the code they cover
```

## Versioning

Releases follow [semantic versioning](https://semver.org). A merge to `main` is tagged and released once lint and the tests pass; merges that land close together can share a version. The title of the merged commit picks the bump: `feat` releases a minor version, and any other [Conventional Commits](https://www.conventionalcommits.org) type, or none, a patch. Until v1.0.0, a minor release may break the API. The [release notes](https://github.com/alserda-nl/go-superspace/releases) list a release's commits by type, without its `chore` commits and those without a type.

## Contributing

Issues and pull requests are welcome. Run `make lint` and `make cover` before opening one. Title the pull request as a [Conventional Commit](https://www.conventionalcommits.org): `main` takes squash merges only, and the maintainers merge each pull request under its title, which picks the next version. A change that breaks the API is titled `feat`, without a `!` after the type, which the release does not read.

## License

MIT
