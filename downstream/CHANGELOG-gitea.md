# Changelog

All notable changes to this component are documented here.

## [0.1.3] - 2026-12-21

### Fixed

- **upstream**: catch up with go-gitea 3ec035e1a2 (`0bd6285`)

## [0.1.2] - 2026-12-20

### Fixed

- **upstream**: catch up with go-gitea 161ba4f11b (`39e3d24`)

## [0.1.1] - 2026-12-19

### Fixed

- **upstream**: catch up with go-gitea 4ac1003bbc (`198c7a1`)

## [0.1.0] - 2026-12-18

### Added

- run a downstream series of database migrations (`9e476ba`)
- **actions**: pause runs at manual validation jobs (`46818a5`)
- **actions**: expire manual validations after a timeout (`54e1c00`)
- **actions**: expose manual validation decisions as job outputs (`0bfc15a`)
- **actions**: email approvers when a manual validation starts (`811c783`)
- **api**: approve or reject manual validation jobs (`73d6be3`)
- **actions**: audit manual validation decisions (`0d1a141`)
- **actions**: open an issue for a manual validation (`f836c5f`)
- **actions**: decide a manual validation from its issue (`0bf0f84`)
- **actions**: customize the texts of a manual validation issue (`2f281ee`)
- **actions**: customize the job panel of a manual validation (`9e47cf3`)
- **actions**: review a manual validation from the run graph (`88c3ebe`)
- **actions**: put the review button under the job name in the graph (`8cc391d`)
- **actions**: widen the review button of the run graph (`f3d01ba`)

### Fixed

- **actions**: keep jobs waiting on a manual validation from being abandoned (`3b97ff6`)
- **actions**: show the decision of a manual validation passed through a rerun (`4a53cb7`)
