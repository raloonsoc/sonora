# Contributing to Sonora

Issues and pull requests are welcome. These rules keep them quick to review.

## Issues

- **Search first**, including closed issues. If yours exists, add your details there.
- **One problem or request per issue.** Two bugs are two issues, even if you found them together.
- **Use the form.** For a bug, the Sonora version, the client and the steps to reproduce matter most.
- **Test the latest release** before you report a bug.
- **Write in English or Spanish.**
- **Remove secrets** from logs and URLs. Subsonic requests carry credentials in the `u`, `p`, `t` and `s` parameters.
- **Security problems:** do not open an issue. [Report them privately](https://github.com/raloonsoc/sonora/security/advisories/new).

### Out of scope

These requests will be closed:

- Sources of music: scrapers, downloaders, or adapters and instructions for a specific service. Sonora only defines the [contract](docs/external-source.md) a user's own source implements.
- Podcasts, jukebox and video.
- Configuration files. Sonora is configured with environment variables only.

## Pull requests

- **Open an issue first** for a new feature, a new dependency, or a change to the API or the database. Small fixes can go straight to a pull request.
- **One change per pull request.** Leave unrelated refactors and formatting out.
- **Branch from `main`** and name the branch after the change: `feat/…`, `fix/…`, `docs/…`, `chore/…`.
- **Title in [Conventional Commits](https://www.conventionalcommits.org/) form**, in English: `fix(streaming): honor the client's maxBitRate`. Pull requests are squashed, so the title becomes the commit on `main` and a line in the release notes.
- **Fill in the template** and link the issue with `Closes #123`.
- **CI must pass** (`lint`, `test` and `build`) before merging.
- **You answer for the code you submit**, whatever tools you used to write it. Be ready to explain it.

### Code

- **Tests:** a bug fix needs a test that fails without it. A new endpoint needs tests for its response and its errors.
- **Database:** write SQL in `internal/db/queries` and run `sqlc generate`. Do not edit `internal/db/sqlc` by hand, and do not add an ORM.
- **Migrations:** add a new numbered `up` and `down` pair. Never edit one that is already on `main`.
- **OpenSubsonic:** follow the [specification](https://opensubsonic.netlify.app/), even where it looks odd. Existing clients depend on it.
- **Comments:** explain why, not what.
- **Documentation:** update the README when you add or change an endpoint, a setting or visible behavior.

The [Development](README.md#development) section of the README covers setup and how to run the tests.

## Releases

Maintainers only:

1. Merge a `chore: bump version to X.Y.Z` pull request that updates `ServerVersion` in `internal/rest/response.go`.
2. Tag that commit on `main` as `vX.Y.Z` and push the tag. The release workflow publishes the image and creates the GitHub release.

## License

Contributions are licensed under the [AGPL-3.0](LICENSE), like the rest of the project.
