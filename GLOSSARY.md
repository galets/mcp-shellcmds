# mcp-shellcmds

Exposes a curated directory of executable files as MCP tools over Streamable HTTP so external callers can run those exact scripts without shell access.

## Language

**Commands Directory**:
The single flat directory configured at startup from which executable files are discovered and exposed.
_Avoid_: Script folder, bin dir, plugin directory

**Command**:
A non-hidden executable file inside the **Commands Directory** that the server exposes as an MCP tool under a matching name.
_Avoid_: Script, action, function, shell tool

**Command Spec**:
Optional metadata attached to a **Command** describing its purpose, accepted parameters, how parameters are passed, and whether it accepts stdin.
_Avoid_: Manifest, config, schema file

**Embedded Spec**:
A **Command Spec** placed inside comment delimiters at the top of a **Command** file, immediately after any shebang line.
_Avoid_: Header comment, inline config, frontmatter

**Sidecar Spec**:
A standalone YAML file sitting next to a **Command** with the same base name (`.yaml` or `.yml`) that supplies its **Command Spec**.
_Avoid_: Companion file, metadata file
