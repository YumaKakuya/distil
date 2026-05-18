# Distil. Configuration Reference

## Overview

Distil. can run without a configuration file. When a `.distil.yml` file is present, it changes scan scope, confidence thresholds, and entry-point recognition.

## Config File Location

Distil. looks for `.distil.yml` using this priority:

1.  **Explicit path**: If `--config /path/to/.distil.yml` is provided, that exact file is loaded. Missing explicit config files are errors.
2.  **Target-relative default**: If `--config` is not provided, Distil. looks for `.distil.yml` in the scan target directory.
3.  **Absent**: If no `.distil.yml` is found at either location, all defaults apply.

Target-relative lookup prevents a config file from the current working directory from accidentally affecting scans of another project.

## Config Keys

### `version` (required)

```yaml
version: 1
```

The schema version. Currently only `1` is defined. Unknown version values are rejected at startup.

### `include` (optional)

```yaml
include:
  - "src/main/java/**/*.java"
```

Glob patterns that limit which files are scanned. If omitted, all `.java` files under the scan target are candidates. Patterns use `**` for recursive matching and `*` for single-segment matching.

include and exclude are applied as a filter pipeline:

1.  All `.java` files under the scan target are discovered.
2.  Files matching any `exclude` pattern are removed.
3.  If `include` is non-empty, only files matching at least one `include`
    pattern are kept.

### `exclude` (optional)

```yaml
exclude:
  - "**/generated/**"
```

Glob patterns that exclude matching files from the scan. Exclude is evaluated after include. Files matching any exclude pattern are removed regardless of include matching.

Common use cases:

- Generated sources (`**/generated/**`)
- Third-party or vendored code (`**/vendor/**`, `**/third-party/**`)
- Build output directories (`**/target/**`, `**/build/**`)

### `min_confidence` (optional)

```yaml
min_confidence: 50
```

The minimum confidence score (0-100) for a finding to appear in output. Findings below this threshold are silently dropped.

Default: `50`. Raise this to reduce noise or lower it for investigative scans.

The CLI flag `--above` overrides this value for a single scan run.

### `entry_points` (optional)

```yaml
entry_points: []
```

Additional entry-point annotations or method signatures to recognize as
live code. Entries use the annotation format `@fully.qualified.Annotation`
or a method signature pattern.

Distil. already recognizes common entry points without configuration:

- `public static void main(String[])`
- `@SpringBootApplication`
- Spring `@Controller`, `@RestController`, `@RequestMapping`,
  `@GetMapping`, `@PostMapping`, etc.
- `@Bean`, `@Component`, `@Service`, `@Repository`
- `@Configuration`, `@SpringBootConfiguration`
- `@Scheduled`, `@EventListener`, `@JmsListener`, `@KafkaListener`
- JUnit `@Test`, `@ParameterizedTest`
- Various Spring Boot lifecycle interfaces

If your project uses custom annotations that make classes or methods live, add them here to prevent false positive dead-code reports.

### `skip_annotations` (optional)

```yaml
skip_annotations:
  - "Generated"
  - "SuppressWarnings"
```

Annotations whose presence on a type or method suppresses dead-code detection. Annotated elements are excluded from dead-code analysis.

Built-in skips (always active regardless of config):

- `@Override` (when on an abstract interface/class method implementation)
- `@Test` and related test annotations
- Spring framework-called method annotations (`@Bean`, `@ModelAttribute`,
  `@InitBinder`, `@ExceptionHandler`)
- JPA entity accessor patterns
- Lombok-generated methods (via annotation recognition)

### `frameworks` (commented out, optional)

```yaml
# frameworks:
#   spring: true
#   lombok: true
#   jpa: true
```

Framework auto-detection is the default behavior. Distil. inspects `pom.xml`, `build.gradle`, and `build.gradle.kts` to detect Spring, Lombok, and JPA usage. Explicit framework flags can be uncommented and set to `false` to disable specific framework recognition.

This key is commented out in the generated `.distil.yml` because auto-detection is the default mode.

## Full Example

```yaml
version: 1

include:
  - "src/main/java/**/*.java"

exclude:
  - "**/generated/**"
  - "**/vendor/**"

min_confidence: 50

entry_points:
  - "MyCustomEntryPoint"
  - "com.example.CustomAnnotation"

skip_annotations:
  - "Generated"
  - "SuppressWarnings"
  - "Deprecated"
```

## CLI Flag Overrides

The following CLI flags override config-file values for a single run:

| Flag | Overrides | Example |
|------|-----------|---------|
| `--above N` | `min_confidence` | `--above 80` |
| `--config path` | Default config lookup | `--config ../my-config.yml` |
| `--layer L3` | Layer filter (not in config) | `--layer L1` |
| `--no-git` | Git-tracked source universe | `--no-git` |
| `--quiet` | Terminal verbosity | `--quiet` |
| `--verbose` | Terminal verbosity | `--verbose` |
| `--format terminal\|json\|sarif` | Output format | `--format json` |

## Known Limits and Design Constraints

1.  **No per-layer confidence thresholds.** `min_confidence` applies globally.
2.  **No per-path configuration.** Include/exclude patterns are global.
3.  **Gradle parsing is pattern-based.** Custom configurations, version catalogs, or custom source sets may not be recognized.
4.  **Multi-module Maven follows declared modules.** Unusual reactor setups may need manual review.
5.  **No config-file merging.** CLI flags override individual keys; config files are not merged with parent or user-level config.
6.  **Config reload requires restart.** Distil. reads `.distil.yml` once at startup.
7.  **No environment-variable interpolation.** Config values are literal strings.
8.  **YAML key order is not significant** beyond standard YAML parsing
    semantics.
