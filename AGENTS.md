## Agent skills

### Issue tracker

Issues and specs live in GitHub Issues for `galets/mcp-shellcmds` via `gh`. See `docs/agents/issue-tracker.md`.

### Triage labels

Default canonical triage labels (`needs-triage`, `needs-info`, `ready-for-agent`, `ready-for-human`, `wontfix`). See `docs/agents/triage-labels.md`.

### Domain docs

Single-context layout (`GLOSSARY.md` + `docs/adr/` at the repo root). See `docs/agents/domain.md`.

### Releasing

CI builds and verifies binaries without auto-releasing. To release a successful GitHub Actions build on demand via `gh`, follow `docs/agents/release.md`.

## Versioning

The version lives in `VERSION` using `major.minor.build` format, starting at `1.0.0`.

- **Every commit** increments `build` (for example, `1.0.0` -> `1.0.1`).
- **New features** increment `minor` and reset `build` to `0` (for example, `1.0.5` -> `1.1.0`).
- **`major`** is changed by a human only.
- Bumps are manual (no git hooks or CI workflows). Include the version tag in the commit subject, for example `(v1.0.1)`.
