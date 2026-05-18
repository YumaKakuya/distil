# Distil.

Find the code your Java project forgot about.

Distil. is a read-only scanner for Java and Spring codebases that reports likely dead code, unwired features, and suspicious public APIs with no in-project callers.

It does not delete code or prove that removal is safe. Instead, it gives developers and coding agents high-signal review candidates before they make source changes.

Use Distil. when you want to:

- Find dead code before it becomes maintenance debt.
- Spot public methods and constructors that no code path appears to call.
- Investigate features that look implemented but may not be wired into runtime behavior.
- Review cleanup candidates with confidence scores instead of guessing from text search.

## Why Distil.

Most codebases have more dead paths than teams realize. Some are safe cleanup candidates. Others are more interesting: half-connected features, stale diagnostics, forgotten API surfaces, or code that explains why a system behaves differently from the way the source appears to promise.

Distil. is built for that review loop. It is not a deletion engine. It is a precision-first signal generator for humans and agents that need to understand where Java code has drifted away from actual use.

## Real-World Signal

Distil. has been tested on internal Java tools, including framework-heavy and agent-facing codebases.

In one recent validation pass, Distil. scanned 117 Java files across two real projects and produced 32 review candidates. One small candidate set led directly to an unwired diagnostic path behind a real tool-visibility bug.

That is the intended shape of the tool: low-noise findings that help reviewers find both cleanup opportunities and suspicious disconnected code paths.

## Current Status

Distil. is in pre-release development. Treat findings as review candidates, not deletion instructions.

| Area | Status |
|------|--------|
| Release stage | `0.1.0-dev` |
| Safety model | Read-only scanner; no file mutation |
| Primary target | Java projects, especially Spring applications |
| Output formats | Terminal, JSON, SARIF |
| Distribution | Source build only until release binaries are published |

Official release binaries are not yet published. For now, install from source.

## What It Detects

| Layer | Detects |
|-------|---------|
| L1 | Orphan Java files |
| L2 | Unused public classes, interfaces, and enums |
| L3 | Unused methods and constructors |
| L5 | Unused Maven and Gradle dependencies |

Distil. prefers precision over recall. When confidence is too low, it should stay silent rather than produce noisy findings.

Example finding:

```text
L3 95% src/main/java/com/example/TaskContextFilter.java:58
   com.example.TaskContextFilter#getCurrentContext()
   Public method with zero project-wide calls.
```

The right next step is review, not blind deletion. This kind of signal may be a cleanup candidate, a missing integration point, or a diagnostic surface that should be wired into an error path.

## Where It Helps

- Cleanup reviews before a refactor.
- Agent-assisted coding reviews where you need compact, high-signal evidence.
- Spring application maintenance, where entry points and framework callbacks can make naive dead-code checks noisy.
- Debugging investigations where a method exists but no project code appears to call it.
- CI or release checks that should report suspicious code without mutating files.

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

It never:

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
- Public APIs may be used by external callers that are not visible inside the scanned repository.
- Reflection, dynamic dispatch, generated code, and custom dependency injection can hide live code.
- Gradle parsing is based on common declaration patterns and may miss custom configurations or version catalogs.
- Multi-module Maven support follows declared modules; unusual reactor setups may need manual review.
- Java is the only supported language in the current release line.

## License

Distil. is licensed under the Apache License 2.0. See [LICENSE](LICENSE).
