# Downstream distribution

This repository is upstream [Gitea](https://github.com/go-gitea/gitea) with
downstream commits on top.

## Branches

- `main` mirrors upstream Gitea `main`. Nothing is committed to it.
- `develop` is upstream `main` with the downstream commits on top. It is the
  default branch, the one that is built and published.
- Feature branches start from `develop` and are merged into it.

## Catching up with upstream

The `downstream-sync` workflow runs every night, or by hand:

1. it merges upstream `main` into `develop`, as one merge commit named
  `fix(upstream): catch up with go-gitea <commit>`;
2. it builds and lints everything, then runs the tests that the downstream
  commits touch (`.github/downstream/check.sh`);
3. it pushes, in one atomic push, `main`, the upstream `v*` tags and `develop`.
  The push is refused if it does not fast-forward, for example when someone
  pushed to `develop` meanwhile.

On a conflict or a failed check nothing is pushed, and an issue titled
"Catching up with upstream Gitea failed" tells which files conflict and how to
solve it locally. `develop` is never rewritten: the downstream commits keep
their hashes and the signatures they were pushed with.

The same script works locally, from a clean `develop` that matches
`origin/develop`:

```sh
.github/downstream/sync.sh merge
.github/downstream/check.sh
.github/downstream/sync.sh sign
.github/downstream/sync.sh push
```

Before the push the merge is committed and signed by the owner of the GPG key
(`sync.sh sign`), so that no commit of `develop` is left to
`github-actions[bot]`. The upstream commits keep their authors and signatures:
some of them are not signed, so the branches cannot require signed commits.

The workflow needs these secrets, only given to the push step:

- `SYNC_TOKEN`: a token that can push to this repository, workflow files
  included (a fine-grained token with the Contents and Workflows read and write
  permissions on this repository);
- `GPG_PRIVATE_KEY` and `GPG_PASSPHRASE`: the key that signs the commits. Its
  first identity is the committer, whose e-mail GitHub must know to show the
  signatures as verified.

After each sync the upstream workflows that do not apply here (releases, bots,
crons, caches) are disabled. Only the `downstream-*` workflows and the pull
request checks stay enabled.

## Versions and releases

The version is the one upstream Gitea gives to its builds of `main`, from the
upstream `v*` tags only, for example `29.0.0+dev-696-g07b48eab19`.

The `downstream-release` workflow publishes each version of `develop`:

- the images `ghcr.io/goabonga/gitea:<version>` and
  `ghcr.io/goabonga/gitea:<version>-rootless`, plus the moving `develop` and
  `develop-rootless` tags, for `linux/amd64` and `linux/arm64`;
- the Linux `amd64` and `arm64` binaries as a GitHub prerelease. The 10 newest
  releases are kept.

Image and release tags write the version with `-` for `+`, for example
`29.0.0-dev-696-g07b48eab19`. They never start with `v`, so they cannot clash
with an upstream tag.

## Database migrations

Downstream migrations do not take Gitea migration numbers: Gitea would later
use the same numbers for its own migrations and skip them on a database that
already has ours. They form a series of their own in
`modelmigration/downstream`, with its version in the `downstream_version`
table, and run after the Gitea migrations.

To add one, append it to the list in `modelmigration/downstream/migrations.go`.
Its number is its position in the list: never remove or reorder an entry.

A database keeps the Gitea migration version of upstream Gitea, so an upstream
Gitea of the same version or newer can still open it; it ignores the downstream
tables and columns.

## Downstream features

- Manual validation of Actions jobs (`uses: gitea/manual-validation`).
