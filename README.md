# go-superspace

Go client for the Superspace DNS API. It reads zones and creates, reads, changes and deletes their records. Its runtime code depends on the Go standard library only.

The module also ships `fakesuperspace`, an in-memory Superspace DNS API for tests.

## Install

```sh
go get github.com/alserda-nl/go-superspace
```

## Usage

```go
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
```

The calls are `Zones.List`, `Zones.ByName`, `Zones.Get` (the zone with its records and name servers), `Records.Get`, `Records.Create`, `Records.Update` and `Records.Delete`. `Zones.ByName` returns the list's entry, without records. The key travels as a bearer token, to the endpoint's scheme and host only.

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

After a 429 the client tries the refused request again, a POST too: after 1 second, doubled up to a minute, plus or minus 20 percent, or after a longer `Retry-After`. Its other requests wait meanwhile, except one that was next in line. Once these waits add up to 11 minutes, with nothing but 429s between them, the client gives up: that call fails with the 429, and so does each later one that gets a 429, until the API answers something else. `WithRateLimitTimeout` sets another time, or 0 to get the first 429 back at once. A call's context ends its wait.

An answer of 500, 502, 503 or 504 is tried again at most 3 times, after 200 milliseconds doubled up to 5 seconds, plus or minus 20 percent, or after a `Retry-After` of up to a minute. A POST is not tried again after one of these, as the API may have stored the record. A connection error is not tried again. `WithMaxRetries(0)` sends every request once, a refused one too.

The logger gets one line per attempt with the method, the path, the status, the attempt's number and the duration, and one line at warn level per wait after a 429. A line never holds a header or a body. An attempt that got no answer, a 429 or a 5xx other than 501 logs at warn level, every other one at debug level.

`WithHTTPClient` sends through a copy of your `http.Client`, with its transport and that transport's timeouts. A `Timeout` on that client also cuts a wait after a 429.

## Errors

Every answer of 400 or above comes back as a `*client.APIError` with the method, the path, the status, the API's messages and code, and the number of attempts.

| Match with `errors.Is` | When |
|---|---|
| `client.ErrNotFound` | a 404 with an empty body: the API does not know the ID. A 404 with a body, from an unknown path or a proxy, does not match |
| `client.ErrUnauthorized` | a 401 |
| `client.ErrZoneNotFound`, `client.ErrAmbiguousZone` | `Zones.ByName` found no zone, or more than one |
| `client.ErrInvalidArgument` | a call with an empty zone or record ID; nothing is sent |
| `client.ErrInvalidConfig` | `client.New` got an empty key or an option it cannot use, such as an `http` endpoint on another machine |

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

	apiClient, err := client.New(fakesuperspace.APIKey, client.WithEndpoint(fake.URL+"/api"))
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

An API key reaches every zone its user reaches, so the marker record is what keeps the tests out of other zones. They write only under a label of their own, new for every run, never change or delete a record that was in the zone before they started, and check at the end of each test that the zone holds what it held before. They refuse to start in a zone that holds records of an earlier run. A run makes about 400 requests.

A `Timeout` on the `http.Client` given to `WithHTTPClient` also cuts a wait after a 429.

## Development

```sh
make lint   # golangci-lint, the version pinned in the Makefile
make test   # every test, with the race detector
make cover  # every test, and how much of the code they cover
```

## Versioning

Releases follow [semantic versioning](https://semver.org). Until v1.0.0, a minor release may break the API.

## Contributing

Issues and pull requests are welcome. Run `make lint` and `make cover` before opening one, and title the pull request as a [Conventional Commit](https://www.conventionalcommits.org).

## License

MIT
