# SDKs

`make sdk` generates Python, TypeScript (fetch) and Go clients from `internal/api/openapi.yaml`
with a pinned OpenAPI Generator (Docker). Output goes to `sdk/generated/` and is not committed.

Honest limits:
* The generators have **not been run in this repository's CI or by the author** (the build
  environment could not execute them). The contract itself is validated on every CI run
  (`make spec-check`).
* The contract documents paths, parameters and the main request bodies, but most responses are
  described only as "ok". Generated clients will therefore return untyped objects for many calls
  until response schemas are added to `openapi.yaml`.
* Nothing is published to PyPI, npm or a Go module proxy.
