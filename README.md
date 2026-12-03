# ClauseChronicle

ClauseChronicle is an offline JSON service for synthetic regulations. A gazette publishes clause versions and corrections in one operation. Investigators can query a case under the record known on a given date, then reconstruct that date with later sources.

## Start

```sh
go test ./...
go run ./cmd/clausechronicle -fixture fixtures/gazettes.json -ledger ledger.json
```

Go 1.23 or later. The service defaults to `127.0.0.1:8080`. Omit `-ledger` for an in-memory run. One process owns the ledger file. The optional fixture submits notices through the same publication service as HTTP and can be replayed on restart. Inputs are synthetic. The service has no external calls.

## HTTP operations

| Method and endpoint | Input | Response |
| --- | --- | --- |
| `GET /health` | None | Current ledger sequence |
| `POST /v1/notices` | One notice shaped like an item in `fixtures/gazettes.json`; a notice may carry `versions`, `corrections` or `retractions` | 201 with receipt for a new notice, 200 with the original receipt and `replay: true` for the same content, 409 for conflicting identity |
| `GET /v1/applicable` | `clause`, `scope`, `on`, `known`, optionally `filed` and `sequence` | Effective result and ledger sequence. `found: false` means no applicable text |
| `POST /v1/compare` | `before` and `after` case objects for the same clause | Both decisions and changes by category |
| `POST /v1/corrections/{notice}/impact` | `cases`, an array of case objects | The effect of the selected gazette on each case using the same case facts and knowledge date immediately before and after the gazette was entered |
| `POST /v1/retractions/{notice}/impact` | `cases`, an array of case objects | The same adjacent-prefix comparison for a withdrawal notice; cases with an empty change list are the matters the withdrawal leaves untouched |
| `POST /v1/snapshots` | `context` with case facts, `roots` with clause keys, optional ledger `sequence` | Fixed prefix, all reachable applicable nodes, unavailable links and edges that close cycles |

Case objects use the same five fields as the applicable query without the ledger sequence. Supply clause keys through `roots` for export. Dates use YYYY-MM-DD. JSON requests are limited to 1 MiB.

```sh
curl -s 'http://127.0.0.1:8080/v1/applicable?clause=waterway-notice&scope=inner-bay&on=2025-04-12&known=2025-04-12'
curl -s 'http://127.0.0.1:8080/v1/applicable?clause=waterway-notice&scope=inner-bay&on=2025-04-12&known=2025-05-12'
curl -s -H 'Content-Type: application/json' -d '{"context":{"scope":"inner-bay","on":"2025-04-12","known":"2025-05-12"},"roots":["waterway-notice"]}' http://127.0.0.1:8080/v1/snapshots
```

The first request returns three days of notice. The second returns five and identifies the correction. With `filed=2025-03-30`, the original seven-day text remains applicable before June 1. Upland cases use the Union text.

## Interpretation

- A notice is visible from its publication date inclusive. A clause applies from its effective date inclusive and expires on its sunset date if supplied. Jurisdiction search follows inner-bay → harbor → union, or upland → union.
- A version names its predecessor by version ID, within the same clause and either the same or a broader scope. A triggered replacement suppresses that predecessor and its ancestry in the applicable scope. Sunset does not revive a replaced predecessor.
- A transition retains the predecessor only if a filing date was supplied, it precedes the filing cutoff, and the case date is before the retention end. Missing filing facts use the ordinary rule. Remaining candidates rank by narrower scope, newer effective date, newer publication date, later ledger sequence and finally ascending version ID.
- A correction changes text only for its target version, with the stated retroactive start. The latest visible correction by publication date and ledger order wins. The original version and both sources remain queryable. A delayed ingestion changes the current reconstruction and can be excluded by pinning the ledger sequence.
- A retraction withdraws one previously published correction, named by its gazette, target version and cited source. A withdrawn correction stops participating in the latest-correction decision, so the answer falls back to an earlier still-valid correction or the original version. An independent correction of the same or another version is never silenced; the retraction impact report lists every supplied case, including those whose result does not change. A retraction that names an unknown correction, the wrong source gazette, an unpublished target or an already-withdrawn correction is rejected with the conflict spelled out. Withdrawals are themselves ledger entries with their own publication date: they apply only once public, and a `sequence` pinned before them still reconstructs the withdrawn text. The `explain` view marks withdrawn errata with their withdrawal evidence and the sourcebook lists the retracting gazettes.
- References name clause keys and resolve using the case context. The export visits each clause once and records cyclic or missing links in traversal order.

## Research and editorial operations

| Endpoint | Purpose |
| --- | --- |
| `GET /v1/scopes` | Display the known jurisdictions and their parent chain. |
| `GET /v1/notices` | Examine gazettes by publication date, jurisdiction, clause, action type (`version`, `correction` or `retraction`) or title. Use the returned sequence and before cursor to continue within the same prefix. |
| `GET /v1/notices/{notice}/sourcebook` | Find the official source, predecessor, successor, errata and the withdrawals of those errata for a notice. The optional known date limits public sources. |
| `POST /v1/search` | Search effective clause text within a supplied case context. |
| `POST /v1/explain`, `POST /v1/scope-comparison` | See the reasons a known version was selected or compare jurisdictions on the same case date. |
| `POST /v1/register-review`, `POST /v1/register-review/csv` | Review a named set of cases against the same set of requested clauses, with optional chronological order. |
| `POST /v1/register-comparison`, `POST /v1/case-history` | Locate material differences as gazettes were added, with case facts and the public deadline fixed. |
| `POST /v1/notices/preview` | Preview validity and effects without committing the notice. |
| `POST /v1/dossiers`, `POST /v1/dossiers/markdown` | Gather a case's applicable rules, reference graph and original sources for review. |
| `POST /v1/reference-register`, `POST /v1/reference-register/csv` | List direct effective referrals, including unresolved targets. Group pagination by source clause. |
| `GET /v1/ledger/integrity` | Inspect publication identity, predecessors, corrections and as-yet unpublished targets within a chosen prefix. |

The same reports can be used on a saved ledger without starting a server. Run `go run ./cmd/clausechronicle audit-ledger -ledger ledger.json` for the ledger check. The `explain-case`, `review-register` and `build-dossier` commands accept a JSON request via `-input`. Use `-sequence` to limit the evidence, `-out` to write a separate report, and `-format csv` or `-format md` for register and dossier exports.
