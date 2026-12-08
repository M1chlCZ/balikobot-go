# Changelog

All notable changes to this project are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to
[Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [0.6.0] - 2026-12-08

### Added

- `SearchBranches` filters the branch list of a carrier service and country by
  name, city or ZIP. The comparison folds case and Czech diacritics, so
  `holesovice` matches `Holešovice`. The street is not searched.
- `NearestBranches` sorts the same list by great-circle distance from a
  reference point. A branch without a valid coordinate pair is skipped, equal
  distances are ordered by branch ID, and a limit of zero or less returns every
  branch with coordinates.
- Both methods read through `Branches`, so `Config.RetryPolicy` applies to
  them, and both return `ErrInvalidRequest` for malformed arguments before any
  request is sent.

### Changed

- The README and the branch path helper document that `ZIPCODES` is not
  implemented. Balíkobot retires the method for all carriers on 2027-02-01;
  branch and postal-code data continues to come from `BRANCHES`.

## [0.5.0] - 2026-12-01

### Added

- `carrier.DSV` (`dsv`) for the URL set that replaces `/dbschenker/*` on
  2027-09-18. `carrier.DBSCHENKER` is a deprecated alias of `carrier.DSV`, and
  `carrier.FromString("dbschenker")` normalizes to `carrier.DSV`, so every
  request uses `/dsv/*` without a public API change.
- The README documents the Pošta bez hranic offer from 2027-01-01: live
  branch data, the Česká pošta service 10 branch ID rule, and the provider's
  rejection of unsupported combinations.

### Changed

- `ResolveBranchID` returns the stored branch ID for Česká pošta service `10`
  (Balík na poštu). The other Česká pošta services and Slovenská pošta keep
  using the branch ZIP without spaces.

## [0.4.1] - 2026-11-16

### Fixed

- ADD reports a matching package's `carrier_error` as `ErrCarrierOutage`,
  including in HTTP error responses. It matches `ErrAmbiguous`. Call
  OVERVIEW to reconcile the EID before attempting another ADD.
- A successful OVERVIEW must contain a package array. A missing or null
  array reports `ErrInvalidResponse` so callers can distinguish an invalid
  reply from an explicit empty list.

## [0.4.0] - 2026-10-13

### Added

- Optional in-memory discovery cache with single-flight refresh
  de-duplication. `DiscoveryCache` provides `Get`, `Set` and `Invalidate`
  with a TTL; `NewCapabilityCache` caches `CarrierCapabilities` results and
  `NewWhoAmICache` caches `WhoAmI` results. The cache is a per-process
  accelerator and never replaces a durable cross-process store.
- Streaming label downloads through `DownloadLabelTo` and
  `DownloadBatchLabelsTo`. They keep the label host allowlist, the fixed
  4 MiB limit, the media-type and magic validation and the error
  classification of the buffered calls, and they validate the magic prefix
  before the first byte reaches the writer.
- Opt-in retry for read-only calls through `Config.RetryPolicy` (total
  attempts, base backoff, optional jitter). The policy applies to `Branches`,
  `Overview`, `Labels`, `OrderViewLabels`, `TrackStatus`, the capability
  discovery calls and the label downloads; `AddPackage`, `OrderBatch`,
  `DropPackage` and `OrderPickup` are never retried automatically.
  `TransientError.RetryAfter` is honored as the floor of the next delay.

## [0.3.0] - 2026-10-23

### Added

- Batch label export through `DownloadBatchLabels`. It requests fresh labels
  for one or more package ids, follows the returned label URL and validates
  the body. A single package id returns a PDF or ZPL body; several package
  ids return a ZIP archive.
- Typed tracking webhook parsing through `TrackingNotification` and
  `ParseTrackingNotifications`. The parser accepts a single status-change
  object or an array of objects and rejects malformed input with
  `ErrInvalidResponse`.

[0.4.1]: https://github.com/M1chlCZ/balikobot-go/compare/v0.4.0...v0.4.1
[0.3.0]: https://github.com/M1chlCZ/balikobot-go/releases/tag/v0.3.0
