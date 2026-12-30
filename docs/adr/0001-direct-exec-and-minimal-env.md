# Direct execution and minimal environment

Execute each **Command** directly via `os/exec` with no shell wrapper (`sh -c`), setting its working directory to the resolved **Commands Directory** and passing only a minimal environment allowlist (`PATH`, `HOME`, `USER`, `LANG`, `LC_ALL`, `TMPDIR`). This prevents argument injection and stops server environment secrets from leaking into scripts, even though it gives up shell conveniences like globbing, pipes, or inline env expansion.

## Considered Options

- **Wrap invocations in `sh -c`**: rejected because it opens a shell-injection surface whenever arguments or filenames contain metacharacters.
- **Inherit the full server environment**: rejected because proxy tokens or credentials set on the server process would be exposed to every **Command**.
