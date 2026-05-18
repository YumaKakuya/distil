# Distil.

Fast dead-code scanner for Java and Spring projects.

Distil. is a read-only CLI static analysis tool that reports likely dead code with confidence scores. It is designed to help humans and coding agents review cleanup candidates before making source changes.

## Current Status

Distil. is in pre-release development. Treat its findings as review candidates, not as automatic deletion instructions.

| Area | Status |
|------|--------|
| Release stage | `0.1.0-dev` |
| Safety model | Read-only scanner; no file mutation |
| Primary target | Java projects, especially Spring applications |
| Output formats | Terminal, JSON, SARIF |
| Distribution | Source build only until release binaries are published |

## What It Detects

| Layer | Detects |
|-------|---------|
| L1 | Orphan Java files |
| L2 | Unused public classes, interfaces, and enums |
| L3 | Unused methods and constructors |
| L5 | Unused Maven and Gradle dependencies |

Distil. prefers precision over recall. When confidence is too low, it should stay silent rather than produce noisy findings.

## Framework Awareness

Distil. recognizes common Java framework patterns that often confuse simple dead-code scanners, including:

- Spring application entry points, controllers, request mappings, scheduled methods, and event listeners.
- Spring framework-called methods such as `@Bean`, `@ModelAttribute`, `@InitBinder`, and `@ExceptionHandler`.
- Spring Data repository interfaces.
- Spring-managed constructors for dependency injection.
- JPA entity accessors and no-args constructors.
- Lombok-generated methods.
- JUnit-style test entry points.
- Reflection patterns that reduce confidence.

Framework awareness reduces false positives, but it does not make deletion risk zero.

## Safety

Distil. is detect-only.

It does not:

- Delete files.
- Edit source code.
- Rewrite build files.
- Apply fixes automatically.

Recommended workflow:

1. Run Distil.
2. Review findings and confidence scores.
3. Make small cleanup changes manually or through a reviewed agent workflow.
4. Run your normal test suite.

## Installation

Official release binaries are not yet published. Until then, build from source:

```bash
go install github.com/YumaKakuya/distil/cmd/distil@latest
```

For a local checkout:

```bash
go build -o distil ./cmd/distil
```

## Usage

Scan the current project:

```bash
distil scan .
```

Scan another project:

```bash
distil scan /path/to/java/project
```

Show only higher-confidence findings:

```bash
distil scan --above 80 .
```

Scan one layer only:

```bash
distil scan --layer L3 .
```

Run without git metadata:

```bash
distil scan --no-git .
```

Summary-only output:

```bash
distil scan --quiet .
```

Current scan flags:

```text
--above int       Show only findings with confidence >= N
--config string   Config file path
--format string   Output format: terminal, json, or sarif
--layer string    Filter by layer: all, L1, L2, L3, L5
--no-git          Do not use git info
--quiet           Summary only
--verbose         Verbose logging
```

## Configuration

Distil. can run without a config file. A `.distil.yml` file can narrow scan scope and add project-specific entry points.

Example:

```yaml
version: 1

include:
  - "src/main/java/**/*.java"

exclude:
  - "**/generated/**"

min_confidence: 50

entry_points: []

skip_annotations:
  - "Generated"
  - "SuppressWarnings"
```

If `--config` is not provided, Distil. looks for `.distil.yml` relative to the scan target.

See [docs/user/configuration.md](docs/user/configuration.md) for details.

## Known Limitations

- Findings are cleanup candidates, not proof that deletion is safe.
- Dynamic framework behavior, reflection, generated code, and custom dependency injection can hide live code.
- Gradle parsing is based on common declaration patterns and may miss custom configurations or version catalogs.
- Multi-module Maven support follows declared modules; unusual reactor setups may need manual review.
- Java is the only supported language in the current release line.

## License

Distil. is licensed under the Apache License 2.0. See [LICENSE](LICENSE).
