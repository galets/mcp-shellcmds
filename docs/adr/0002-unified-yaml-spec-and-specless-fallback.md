# Unified YAML Command Spec with spec-less fallback

Use a single YAML schema for both **Embedded Specs** (`# ---` comment block immediately after any shebang) and **Sidecar Specs** (`<filename>.yaml` or `<filename>.yml`), while still exposing non-hidden executable files that have no **Command Spec** with a bare description, variadic positional `args`, and optional `stdin`. Fail fast at startup when a **Command** defines both spec forms or when an orphan sidecar `.yaml`/`.yml` file has no matching executable **Command**.

## Considered Options

- **Require a spec for every Command**: rejected so simple scripts can be dropped into the **Commands Directory** and used immediately without boilerplate.
- **Separate formats for comments vs. sidecars (e.g. JSDoc-style tags vs. YAML)**: rejected to avoid maintaining two parsers, validators, and documentation sets.
- **Silently ignore orphan sidecars or pick a winner on conflicts**: rejected because typos or forgotten `chmod +x` would otherwise disappear silently.
