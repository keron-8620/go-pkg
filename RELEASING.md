# Releasing the modules

This repository contains five independently versioned Go modules. Each module
gets its own tag, because Go requires tags of the form `<module>/vX.Y.Z` when a
module lives in a subdirectory of a repository.

| Module | Tag prefix | Current tag |
| --- | --- | --- |
| `archive` | `archive/` | none |
| `cryptoutil` | `cryptoutil/` | `cryptoutil/v0.1.2` |
| `errorx` | `errorx/` | `errorx/v0.3.0` |
| `fileutils` | `fileutils/` | none |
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

## Tag and publish

Tags are created from the **repository root**, then pushed:

```bash
git tag archive/v0.1.0
git tag fileutils/v0.1.0
git tag serializer/v0.1.0
git tag cryptoutil/v0.2.0
git push origin archive/v0.1.0 fileutils/v0.1.0 serializer/v0.1.0 cryptoutil/v0.2.0
```

`errorx` already has `errorx/v0.3.0` locally; push it with the others if it has
not been published yet.

## Verify

Wait for the Go module proxy to observe the tags (usually seconds), then:

```bash
for m in archive cryptoutil errorx fileutils serializer; do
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
