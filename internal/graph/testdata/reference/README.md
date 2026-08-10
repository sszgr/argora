# Reference Graph Runtime Fixture

This directory contains the deterministic G0-05 input manifest for current-runtime versus experimental Graph Runtime parity.

`manifest.json` is declarative test data. It does not call an online model. A future harness must provide scripted worker, validation, reviewer, decision, restart, Git, and report adapters that consume the injections exactly once in listed order.

Its schema family is `argora.graph-parity-fixture/v1`. It is parity test input and is explicitly not an `argora.graph/v1` Graph storage envelope.

Fixture rules:

- Treat `logical_id` values as stable cross-runtime comparison identities.
- `canonical_input` is the authoritative complete approved proposal, PRD, task graph, review/retry/timeout/execution policy, and acceptance contract; `approved_input` is only a convenient identity summary. `canonical_input.task_graph` uses the exact current `internal/taskgraph.Graph` JSON schema and must pass `taskgraph.Load` plus `taskgraph.Validate`; policies not represented by that schema live in sibling `execution_policy`.
- To verify `canonical_input_digest`, recursively sort object keys by Unicode code point, preserve array order, JSON encode `canonical_input` without insignificant whitespace, encode as UTF-8 without BOM, and compute SHA-256. Compare lowercase hex with the declared value.
- To verify `full_fixture_input_digest`, resolve every listed JSON Pointer in `projection_paths`, construct an object keyed by those pointer strings, then apply the same canonicalization and hash rules. This covers the approved contract plus task definitions, scripted attempts and outcomes, concurrency/rework controls, integration and submit controls, owner decisions, report timing, and restart controls. It excludes declared expected outputs, evidence assertions, and digest fields.
- Both runtime variants must record both identical digests. Any approved or injected semantic change requires a reviewed digest update.
- Create a fresh temporary Git repository and isolated Argora home for every uninterrupted or checkpoint case.
- Use POSIX shell semantics for declared validation commands.
- Run one uninterrupted case plus one fresh case for each recovery checkpoint.
- Reject unused or missing injections, extra attempts, early dependent dispatch, more than two concurrent tasks, duplicate integration/submit, or absent evidence.
- Do not update expected values from observed runtime output without architecture review; this is a contract fixture, not a snapshot convenience.

The narrative and evidence expectations are defined in `docs/internal/graph/reference-scenario.md` and `docs/internal/graph/parity-contract.md`.
