# balikobot-go

`balikobot-go` is a Go client for the Balíkobot shipping API v2. It uses only
the standard library and the `balikobot` package, so it adds no dependencies
to your build.

The client covers branches, packages, labels, tracking, pickup orders and
account capabilities. It can export labels in batches or as a stream, parse
tracking webhooks, cache carrier discovery in memory, and retry read-only calls
when you opt in.

## Install

```sh
go get github.com/m1chlcz/balikobot-go
```

Go 1.27 or later is required. Only a loopback test server may use the `http`
scheme; every other base URL must use `https`.

## Quick start

Create a client with your API user and API key. The client sends the
credentials as HTTP Basic authentication. Then add a package, get a label URL
and read the tracking status.

```go
package main

import (
	"context"
	"log"
	"time"

	balikobot "github.com/m1chlcz/balikobot-go"
	"github.com/m1chlcz/balikobot-go/carrier"
	"github.com/m1chlcz/balikobot-go/country"
	"github.com/m1chlcz/balikobot-go/currency"
)

func main() {
	client, err := balikobot.New(balikobot.Config{
		User:    "api-user",
		APIKey:  "api-key",
		Timeout: 15 * time.Second,
	})
	if err != nil {
		log.Fatal(err)
	}
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	result, err := client.AddPackage(ctx, carrier.PPL, balikobot.AddPackageRequest{
		EID:         "order-2026-000123-S1",
		ServiceType: "1",
		RecName:     "Example Recipient",
		RecStreet:   "Example 1",
		RecCity:     "Praha",
		RecZip:      "11000",
		RecCountry:  country.CZ,
		RecPhone:    "+420777000000",
		WeightKG:    1.5,
		LengthCM:    30,
		WidthCM:     20,
		HeightCM:    10,
		Price:       1000,
		CODCurrency: currency.CZK,
	})
	if err != nil {
		log.Fatal(err)
	}

	labelURL, err := client.Labels(ctx, carrier.PPL, result.PackageID)
	if err != nil {
		log.Fatal(err)
	}
	log.Print(labelURL)

	status, err := client.TrackStatus(ctx, carrier.PPL, result.CarrierID)
	if err != nil {
		log.Fatal(err)
	}
	log.Print(status.StatusText)
}
```

## Enums

Carrier, currency and country values are typed, not plain strings. Three
subpackages hold the types:

| Package | Type | Format | Common constants |
| --- | --- | --- | --- |
| `carrier` | `carrier.Code` | `^[a-z0-9]{2,32}$` | `DSV`, `PPL`, `DPD`, `DPDCZ`, `DPDSK`, `GEIS`, `GLS`, `INTIME`, `CP`, `CESKAPOSTA`, `BALIKOVNA`, `ZASILKOVNA`, `SP`, `ULOZENKA` |
| `currency` | `currency.Code` | ISO 4217 `^[A-Z]{3}$` | `CZK`, `EUR`, `USD`, `GBP`, `PLN`, `HUF`, `RON`, `BGN`, `HRK`, `CHF`, `NOK`, `SEK`, `DKK` |
| `country` | `country.Code` | ISO 3166-1 alpha-2 `^[A-Z]{2}$` | EU member states plus `GB`, `CH`, `NO`, `IS`, `LI`, `UA`, `RS`, `BA`, `ME`, `MK`, `AL`, `TR`, `US`, `CA` |

Every type has a `Valid` and a `String` method. Use `FromString` for a value
that has no constant. The function trims whitespace, normalizes the case and
accepts any well-formed code, so custom carriers, currencies and countries
work:

```go
custom, err := carrier.FromString("MyCarrier99")
if err != nil {
	return err
}
result, err := client.AddPackage(ctx, custom, request)
```

The types keep the wire values compile-time safe: a function that expects a
`carrier.Code` rejects a bare string, and a mistyped constant fails the build.
The JSON form stays a plain string, so the wire contract does not change.

ADD still accepts only `currency.CZK` and `currency.EUR` as `cod_currency`,
because the carriers require one of those two values. Other well-formed
currency codes are rejected before the request.

### Version 0.2.0

Version 0.2.0 changes every carrier, currency and country parameter from
`string` to the typed codes. This is a breaking change from v0.1.0. Update
every call to use the new types, for example
`client.Labels(ctx, carrier.PPL, packageID)`.

### DSV replaces DB Schenker

Balíkobot retires the `/dbschenker/*` URL set on 2027-09-18. The `/dsv/*` set
has the same attributes and behavior. The client now sends `carrier.DSV`
(`"dsv"`) for both the new constant and the deprecated
`carrier.DBSCHENKER` alias. `carrier.FromString("dbschenker")` also returns
`carrier.DSV`, so a stored legacy slug moves to the new endpoint without a
separate mapping:

```go
code, err := carrier.FromString("dbschenker")
// code == carrier.DSV, requests use /dsv/*
```

No request fields change. Replace `carrier.DBSCHENKER` with `carrier.DSV`
when convenient; the alias stays for source compatibility.

### Pošta bez hranic from 2027-01-01

The provider takes the Pošta bez hranic offer directly from the carrier from
2027-01-01. The wire format does not change, but the live data does:

- Use `Branches` for pickup points. Carrier-deleted places disappear from the
  list within hours, so do not cache it as a permanent catalogue.
- Česká pošta service `10` (Balík na poštu) needs a real `branch_id`.
  `ResolveBranchID` now returns the stored branch ID for service `10` and
  keeps the branch ZIP for the other Česká pošta services.
- The provider rejects unsupported service, country and COD combinations and
  unsupported add-on services instead of ignoring them. Treat the rejection as
  a permanent `ErrRejected`; use `ActivatedServices`, `Countries` and
  `Branches` to render only the current offer.
- A pickup point must be in the recipient country.

### ZIPCODES retired on 2027-02-01

The client does not implement the `ZIPCODES` method. Balíkobot retires it for
all carriers on 2027-02-01, so do not add a call to
`/{carrier}/zipcodes/...`. Pickup points and their postal codes come from
`Branches`, `SearchBranches` and `NearestBranches`.

## Methods

| Method | Endpoint | Purpose |
| --- | --- | --- |
| `Branches` | `GET /{carrier}/branches/...` | Lists the branches of a service and country |
| `SearchBranches` | `GET /{carrier}/branches/...` | Lists the branches whose name, city or ZIP matches a query |
| `NearestBranches` | `GET /{carrier}/branches/...` | Lists the branches sorted by distance from a point |
| `AddPackage` | `POST /{carrier}/add` | Creates one package. ADD is idempotent on `eid` |
| `Overview` | `GET /{carrier}/overview` | Lists the packages that ORDER has not closed |
| `Labels` | `POST /{carrier}/labels` | Gets a fresh label URL for one package |
| `DownloadBatchLabels` | `POST /{carrier}/labels` | Gets and downloads the labels of one or more packages |
| `DownloadBatchLabelsTo` | `POST /{carrier}/labels` | Streams the labels of one or more packages to an `io.Writer` |
| `OrderViewLabels` | `GET /{carrier}/orderview/{order_id}` | Gets the label URL of a closed order |
| `DownloadLabel` | `GET` the label URL | Downloads the label body |
| `DownloadLabelTo` | `GET` the label URL | Streams the label body to an `io.Writer` |
| `TrackStatus` | `POST /{carrier}/trackstatus` | Reads the tracking status of one package |
| `ParseTrackingNotifications` | none | Parses a tracking webhook body into typed notifications |
| `OrderBatch` | `POST /{carrier}/order` | Hands one package to the carrier batch |
| `DropPackage` | `POST /{carrier}/drop` | Removes one package before ORDER |
| `OrderPickup` | `POST /{carrier}/orderpickup` | Books one physical collection |
| `WhoAmI` | `GET /info/whoami` | Reads the account and carrier data |
| `ActivatedServices` | `GET /{carrier}/activatedservices` | Lists the activated services |
| `Countries` | `GET /{carrier}/countries4service` | Lists the destination countries |
| `COD` | `GET /{carrier}/cod4services` | Lists the cash-on-delivery destinations |
| `CarrierCapabilities` | `GET` the discovery endpoints | Discovers the contracted carriers and services |
| `ResolveBranchID` | none | Chooses the branch id or the branch zip for an ADD request |

## Branch discovery

`SearchBranches` and `NearestBranches` read the same list as `Branches` and
filter or sort it on the client, so `Config.RetryPolicy` applies to both. They
accept the carrier and country codes as strings and normalize them like
`carrier.FromString` and `country.FromString` do.

`SearchBranches` returns the branches whose name, city or ZIP contains the
query. The comparison folds case and Czech diacritics, so `holesovice` matches
`Holešovice` and `PLZEN` matches `Plzeň`. The street is not searched.

```go
branches, err := client.SearchBranches(ctx, "cp", "10", "CZ", "holesovice")
```

`NearestBranches` sorts the branches by great-circle distance from a reference
point, closest first. A branch without a valid coordinate pair is skipped, and
equal distances are ordered by branch ID. A limit of zero or less returns every
branch with coordinates.

```go
branches, err := client.NearestBranches(ctx, "cp", "10", "CZ", 50.0755, 14.4378, 5)
```

A blank query, a malformed carrier or country code and a reference point
outside the valid range return `ErrInvalidRequest` before any request is sent.

## Errors

Use `errors.Is` to check these sentinel errors.

| Error | Meaning | Action |
| --- | --- | --- |
| `ErrInvalidRequest` | The arguments are not valid. The client sent no request. | Correct the input. Do not retry. |
| `ErrRejected` | The provider refused the data permanently. | Correct the data. Do not retry. |
| `ErrUnavailable` | The provider is unavailable, or the request never left the client. | Retry later. |
| `ErrNotFound` | The carrier has no tracking data yet. | Poll again later. |
| `ErrAmbiguous` | A mutating call can have reached the provider. | Reconcile with `Overview`. Then retry. |
| `ErrCarrierOutage` | ADD returned `carrier_error` for this EID. This also matches `ErrAmbiguous`. | Reconcile the EID with `Overview` before another ADD. |
| `ErrInvalidResponse` | The answer violates the protocol. | Inspect the provider. Do not retry blindly. |

When a JSON endpoint answer carries a `Retry-After` header, `ErrUnavailable`
wraps a `TransientError` with the `RetryAfter` field. Use `errors.As` to read
it. `OrderPickup` classifies an HTTP 429 answer as `ErrRejected`. The branch,
label download and capability calls return the bare `ErrUnavailable`.

```go
var transient *balikobot.TransientError
if errors.As(err, &transient) && transient.RetryAfter > 0 {
	time.Sleep(transient.RetryAfter)
}
```

By default the client sends no automatic retry: one call is one HTTP attempt.
`Config.RetryPolicy` opts read-only calls into bounded automatic retries, and
mutating calls are never retried automatically. See [Retries](#retries).

## Retries

Every call performs exactly one HTTP attempt by default. Set
`Config.RetryPolicy` to retry read-only calls:

```go
client, err := balikobot.New(balikobot.Config{
	User:   "api-user",
	APIKey: "api-key",
	RetryPolicy: balikobot.RetryPolicy{
		MaxAttempts: 4,
		BaseBackoff: 200 * time.Millisecond,
	},
})
```

- `MaxAttempts` is the total number of attempts, including the first. Values
  below two disable retries.
- `BaseBackoff` is the delay before the first retry. Each following retry
  doubles the delay, capped at 30 seconds. Zero selects
  `DefaultRetryBackoff`. `Jitter` spreads every delay over a random interval
  from zero to the computed delay.
- A provider `Retry-After` hint (`TransientError.RetryAfter`) is always the
  floor of the next delay.

The policy applies only to read-only calls: `Branches`, `Overview`, `Labels`,
`OrderViewLabels`, `TrackStatus`, `WhoAmI`, `ActivatedServices`, `Countries`,
`COD`, `CarrierCapabilities` and the label downloads. `SearchBranches` and
`NearestBranches` read through `Branches`, so they follow the same policy. `AddPackage`,
`OrderBatch`, `DropPackage` and `OrderPickup` always perform exactly one
attempt, so an ambiguous mutation is never duplicated automatically. A
streaming label download retries only while no byte has reached the writer;
after a partial write the call fails and the caller decides how to recover.

## Response limits

The client reads every JSON body with a hard limit of 8 MiB. Set
`Config.MaxResponseBytes` to change the limit. Label and batch label
downloads, buffered or streamed, use a fixed limit of 4 MiB. The client
refuses redirects and compares the response `Content-Type` with the expected
media type before it decodes the body.

## Capability cache

`DiscoveryCache` is an optional in-memory TTL cache with single-flight
refresh de-duplication for discovery results. Use it explicitly around
`CarrierCapabilities` or `WhoAmI`; the client never enables a cache on its
own:

```go
cache := balikobot.NewCapabilityCache(5 * time.Minute)
carriers, err := cache.Get(ctx, "account", func(ctx context.Context) ([]balikobot.Carrier, error) {
	return client.CarrierCapabilities(ctx)
})
```

`Get` runs the refresh only on a miss or an expired entry, and concurrent
Gets for the same key share one refresh. `Set` stores a value directly and
`Invalidate` drops an entry. The cache is a per-process accelerator only: two
processes keep separate entries, so it cannot replace cross-process
persistence. A database-backed or otherwise durable shared cache must stay
the authoritative source, with the in-memory cache as a read-through layer in
front of it. A failed refresh is not stored. Cached values are shared between
Gets, so treat the returned slices and maps as read-only. `NewWhoAmICache`
and `NewDiscoveryCache[T]` cover other discovery results.

## Account mode

Set `Config.LiveAccount` to `true` or `false` to verify the account before each
mutating call. The client calls WHOAMI and compares the `live_account` flag. A
mismatch blocks the write before the client sends it. A successful result stays
valid for five minutes. If `Config.LiveAccount` is nil, the client skips this
check.

## Label hosts

The client accepts label URLs only from the Balíkobot label hosts, or from the
base URL origin for a loopback test server. Set `Config.LabelHosts` to replace
the default allowlist with other hosts. A leading dot selects a subdomain
suffix match; it does not match the bare domain.

## Batch labels

`DownloadBatchLabels` requests fresh labels for one or more packages and
downloads the label body in one step. A single package id returns a PDF or ZPL
body; several package ids return a ZIP archive. The method uses the label host
allowlist and the fixed 4 MiB label limit, and it accepts at most 1000 package
ids per request.

```go
labels, mediaType, err := client.DownloadBatchLabels(ctx, carrier.PPL, packageIDs)
if err != nil {
	return err
}
response.Header().Set("Content-Type", mediaType)
if _, err = response.Write(labels); err != nil {
	return err
}
```

## Label streaming

`DownloadLabelTo` and `DownloadBatchLabelsTo` fetch a label URL and stream the
validated body to an `io.Writer` without buffering it in memory:

```go
mediaType, err := client.DownloadBatchLabelsTo(ctx, carrier.PPL, packageIDs, response)
if err != nil {
	return err
}
response.Header().Set("Content-Type", mediaType)
```

They keep every safety property of the buffered calls: the label host
allowlist, the fixed 4 MiB label limit, the media-type check and the PDF, ZPL
and ZIP magic prefix check. The prefix is validated before the first byte
reaches the writer, but a cap violation or a mid-stream failure can leave
partial output, so use the buffered calls when the output must be
all-or-nothing. `DownloadBatchLabelsTo` returns the validated media type;
`DownloadLabelTo` returns only the error, because a single label is always a
PDF or ZPL body. An error returned by the writer is returned unchanged.

## Tracking webhooks

`ParseTrackingNotifications` turns the body of a Balíkobot tracking webhook
into typed notifications. It accepts a single JSON object or an array of
objects. Every entry must identify the package through `package_id`, `eid` or
`carrier_id` and carry a decimal `status_id` or `status_id_v2` together with a
status description in `name` or `status_text`. A malformed body or a missing
required field returns `ErrInvalidResponse`.

```go
notifications, err := balikobot.ParseTrackingNotifications(body)
if err != nil {
	return err
}
for _, notification := range notifications {
	log.Printf(
		"%s: %s %s",
		notification.CarrierID, notification.StatusID, notification.StatusText,
	)
}
```

## Development

Run the checks from the module root:

```sh
gofmt -l .
go vet ./...
go test -race ./...
```

The tests use `httptest` servers. They use no real credentials and no external
network.

## Support

If this project helps you, you can support its development.

[![Support me on Ko-fi](https://ko-fi.com/img/githubbutton_sm.svg)](https://ko-fi.com/m1chl)
<a href="https://buymeacoffee.com/xdujifyzvt"><img src="https://cdn.buymeacoffee.com/buttons/v2/default-yellow.png" alt="Buy me a coffee" height="30"></a>

## License

MIT. See [LICENSE](LICENSE).
