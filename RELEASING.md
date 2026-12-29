# Releasing the modules

This repository contains seven independently versioned Go modules. Each module
gets its own tag, because Go requires tags of the form `<module>/vX.Y.Z` when a
module lives in a subdirectory of a repository.

| Module | Tag prefix | Current tag |
| --- | --- | --- |
| `archive` | `archive/` | none |
| `cryptoutil` | `cryptoutil/` | `cryptoutil/v0.1.2` |
| `db` | `db/` | none |
| `errorx` | `errorx/` | `errorx/v0.4.0` (next: `v0.5.0`) |
| `fileutils` | `fileutils/` | `fileutils/v0.1.0` (next: `v0.2.0`) |
| `remote` | `remote/` | none |
| `serializer` | `serializer/` | none |

## Before tagging

1. All tests pass in every module:

   ```bash
   make check          # installs pinned lint/vuln tools, runs lint + govulncheck + go test -race
   ```

2. `CHANGELOG.md` has no `Unreleased` section left for the version being
   released. Move entries under `## [X.Y.Z] - YYYY-MM-DD`.
3. The module's `go.mod` contains only direct dependencies that the package
   actually needs; run `go mod tidy` inside the module.
4. `README.md` examples compile against the public API (the evaluation that
   produced this checklist found stale `Result`/`MkdirAll` examples).
5. The commit is on `master` and pushed to the remote used for module
   resolution (currently `origin`, `git@gitee.com:keion8620/go-pkg.git`).
6. Cross-module requirements point at **published** tags. `errorx v0.5.0` is
   not published yet: `db/go.mod` and `remote/go.mod` require `errorx v0.5.0`
   and carry a development-only
   `replace github.com/keron-8620/go-pkg/errorx => ../errorx`.
   `fileutils v0.1.0` is published and both modules depend on it directly. Tag
   and publish `errorx/v0.5.0` and `fileutils/v0.1.0` first, then remove the
   `replace` lines from `db/go.mod` and `remote/go.mod`, re-run `go mod tidy`
   in both, and tag `db/v0.1.0` and `remote/v0.1.0`; a `replace` is not
   visible to downstream consumers, so
   `go get github.com/keron-8620/go-pkg/db@v0.1.0` or
   `go get github.com/keron-8620/go-pkg/remote@v0.1.0` would fail while it
   remains.

## Tag and publish

Tags are created from the **repository root**, then pushed. `errorx` and
`fileutils` must be tagged before `db` and `remote` because both require the
new versions:

```bash
git tag errorx/v0.5.0
git tag archive/v0.1.0
git tag fileutils/v0.1.0
git tag serializer/v0.1.0
git tag cryptoutil/v0.2.0
git push origin errorx/v0.5.0 archive/v0.1.0 fileutils/v0.1.0 serializer/v0.1.0 cryptoutil/v0.2.0

# After errorx/v0.5.0 and fileutils/v0.1.0 are published and the development
# replace has been removed from db/go.mod and remote/go.mod:
git tag db/v0.1.0
git tag remote/v0.1.0
git push origin db/v0.1.0 remote/v0.1.0
```

`errorx/v0.4.0` is already tagged; the next release is `v0.5.0` with the
7-digit error code layout and the Registry/response hardening changes.

## Verify

Wait for the Go module proxy to observe the tags (usually seconds), then:

```bash
for m in archive cryptoutil db errorx fileutils remote serializer; do
  go list -m github.com/keron-8620/go-pkg/$m@latest
done
```

`@latest` must resolve to the tag just pushed, not to a pseudo-version. If it
still reports `no matching versions`, check that the tag was pushed and that the
repository is publicly readable by the proxy.

## After publishing

- Update the install snippets in `README.md` / `README.en.md` with real versions.
- Keep `go.mod` requirements on other modules at the published versions, not on
  `v0.0.0` pseudo-versions.
- Record the release date in each module's `CHANGELOG.md`.
