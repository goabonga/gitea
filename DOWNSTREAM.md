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

The workflows need these secrets, given to the sync only in its push step and
to the release only in the jobs that build nothing:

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

Versions come from [multicz](https://goabonga.github.io/multicz/)
(`multicz.toml`), from the Conventional Commits of the first-parent history of
`develop`: the commits that upstream brings in never count, each catch-up
counts as one `fix(upstream)` patch. Two components are released, each with
its own version and its own changelog in `downstream/`:

- `gitea`, the application, tagged `gitea-v<version>`: the Linux `amd64` and
  `arm64` binaries, with their `SHA256SUMS` and a GPG signature (`.asc`) of
  each file, attached to the GitHub release;
- `image`, tagged `image-v<version>`: the images
  `ghcr.io/goabonga/gitea:<version>` and `<version>-rootless`, plus `latest`
  and `latest-rootless`, for `linux/amd64` and `linux/arm64`. The label
  `dev.goabonga.gitea.version` tells the version of the application inside.

A release of the application releases the image with the same kind of bump. A
change of the image files alone (`Dockerfile`, `Dockerfile.rootless`,
`docker/`), such as a new base image, only releases the image. To release
without a new commit, for example to rebuild the image on an updated base
image, run the `downstream-release` workflow by hand with `force` set to
`image:patch`.

The `downstream-release` workflow runs on each push to `develop`. The release
commit and the tags are signed by the owner of the GPG key, and the GitHub
releases are made with `SYNC_TOKEN`. The binaries are built without the key or
the token, then signed by a job that builds nothing.

The tags never start with `v`, so they cannot clash with an upstream tag.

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
