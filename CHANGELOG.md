# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.0.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Security

- **Secure tar extraction hardening** for container-to-host file copies
  - New `internal/dockerx/secure_extract_linux.go`: descriptor-based,
    kernel-enforced extraction security primitive (Linux only, `go:build linux`)
  - Refactored `CopyFromContainer` to use a two-layer security architecture:
    layer 1 — `safeExtractPath` lexical validation (null bytes, absolute paths,
    `../` traversal); layer 2 — `secureExtractor` fd-based traversal with
    `openat2(RESOLVE_BENEATH | RESOLVE_NO_MAGICLINKS)` (Linux 5.6+)
  - File creation uses `O_NOFOLLOW` to prevent writing through a symlink at
    the final path component
  - Symlink creation uses `symlinkat` relative to a secured parent fd
  - Hardlink creation uses `openat(O_NOFOLLOW)` + `fstat(S_IFREG)` +
    `linkat(AT_EMPTY_PATH)`, with `/proc/self/fd` fallback for WSL2
  - `validateSymlinkTarget` rejects archive symlinks whose target escapes the
    extraction root while permitting internal absolute/relative symlinks
  - Fallback path (Linux <5.6 / WSL2 EXDEV): component-by-component `openat`
    with `/proc/self/fd` verification — a narrower but still protective race
    window compared to the kernel-atomic `openat2` path
  - New security test suites: `internal/dockerx/copy_test.go` (33 tests) and
    `internal/dockerx/copy_security_test.go` (15 tests, Linux-only), covering
    path traversal, absolute paths, null bytes, malicious/pre-existing symlinks,
    symlink pivots, symlink chains/cycles, hardlink attacks, hardlink
    symlink-source rejection, final-component races, directory races, TOCTOU
    resistance, and path-prefix collision

## [1.4.2] - 2026-08-08

### Fixed
- **CLI stub commands now return errors instead of silent success**
  - `gacils list`, `gacils init`, `gacils doctor`, `gacils setup`, and
    `gacils setup-python` previously printed "not implemented yet" and exited
    with code 0 (success)
  - These commands now return a proper error (exit code 1) with a helpful hint
    and a link to the issue tracker for updates
  - Prevents users from mistaking unimplemented commands for successful ones

### Documentation
- Fixed CLI command listing in README.md
  - `gacils clean` was missing from the Commands section of the usage block
  - Now listed alongside `gacils run` in the `gacils [command] [flags]` output

### Release & Verification
- **Pre-release validation script** (`scripts/validate-release.sh`)
  - Checks for nil-returning stub commands (exit code 0 traps)
  - Runs unit tests, builds binary, verifies `--help` output
  - Validates CHANGELOG and README are updated
  - Verifies `clean --dry-run --force` works
  - Runs race detector on CLI package
- **Install-from-tag testing** (`scripts/test-install-from-tag.sh`)
  - Verifies a release tag contains all claimed features
  - Checks clean command implementation, stub behavior, README, and CHANGELOG
- **Automated Go release tests** (`test/release/release_test.go`)
  - Runs on tagged commits to verify tag integrity
  - Tests: clean command exists, no nil-returning stubs, README mentions
    `gacils clean`, CHANGELOG has release section

### Maintenance
- Generated test binaries and artifacts are now ignored by Git
  - `test/e2e/gacils`, `test/integration/gacils`, and
    `test/integration/.gacils-artifacts/` added to `.gitignore`

### Installation
```bash
go install github.com/0n6k4v-Coder/github-action-ci-local-simulator/cmd/gacils@v1.4.2
```

## [1.4.1] - 2026-08-07

### Added
- **`gacils clean` command** for Docker resource cleanup
  - `gacils clean --dry-run` — Preview what would be removed (safe)
  - `gacils clean` — Light cleanup (stopped containers + dangling images)
  - `gacils clean --all` — Full cleanup (volumes + build cache)
  - `gacils clean --images` — Remove unused images (24h safety filter)
  - `gacils clean --prune-images` — Remove ALL images (aggressive)
  - `gacils clean --force` — Skip confirmation prompt
- README.md documentation for clean command

### Safety Features
- Default is safe (only removes stopped containers + dangling images)
- Confirmation prompt (unless `--force`)
- Dry-run mode to preview before removing
- 24h safety filter for images

### Note
The clean command was implemented after v1.4.0 was tagged. Users must
install v1.4.1 or later to access this feature.

### Installation
```bash
go install github.com/0n6k4v-Coder/github-action-ci-local-simulator/cmd/gacils@v1.4.1
```

## [1.4.0] - 2026-08-07

### Fixed
- **Critical:** gacils no longer hangs after workflow completion
  - Replaced WaitContainer with StopContainer for ephemeral containers
  - Containers using `tail -f /dev/null` entrypoint now stop correctly
  - Fixes integration test hangs and production hangs
- ParsePlatform now correctly handles 3-part platform strings (os/arch/variant)
  - e.g., `linux/amd64/v2` now parses as `("linux", "amd64/v2", nil)`
- Race condition in test mocks (added mutex to mockJobRunnerForFilter)

### Added
- **Universal Makefile** for Go projects
  - Auto-detects Go binary (PATH + common locations)
  - Falls back to Docker if Go not found
  - Mounts Docker socket for integration tests
  - Targets: `test`, `test-unit`, `test-integration`, `build`, `vet`, `fmt`, `lint`, `clean`
  - Works on Linux, macOS, Windows (WSL2/Git Bash)
- Complete implementation of all 7 CLI flags (no more "not yet implemented" warnings)

### Changed
- Default test timeout increased from 120s to 10m (Makefile)
- Parallel test timing threshold adjusted from 5.5s to 10s (accounts for Docker overhead)

### Complete CLI Flag Reference
| Flag | Description | Default |
|------|-------------|---------|
| `-W, --workflow` | Path to workflow file or directory | `.github/workflows/` |
| `-j, --job` | Run only the specified job | (all jobs) |
| `--dry-run` | Print execution plan without running | false |
| `--offline` | Skip image pulls, use local images only | false |
| `-p, --parallel` | Max concurrent jobs (0 = unlimited) | 0 |
| `--platform` | Docker platform for image pulls | (host platform) |
| `--crlf` | Line ending handling: convert, preserve, error | convert |

## [1.3.1] - 2026-08-06

### Fixed
- WSL2 + Docker Desktop compatibility
  - Fixed: "failed to connect to the docker API at unix:///var/run/docker.sock"
  - Now uses `client.FromEnv` which auto-detects socket paths
  - Supports WSL2 sockets: `~/.docker/desktop/docker.sock`, `/mnt/wsl/docker-desktop/docker.sock`
  - Respects `DOCKER_HOST` environment variable
  - Includes API version negotiation

### Changed
- Refactored Docker client creation to use `dockerx.CreateDockerClient()`
- Simplified Docker client initialization across codebase

## [1.3.0] - 2026-08-06

### Added
- Complete end-to-end (E2E) test coverage
  - 18 E2E test cases across 6 test suites
  - Basic workflow tests (single job, multi-step, env vars)
  - Matrix expansion tests (basic, include, exclude)
  - Job dependency tests (linear, diamond, failure propagation)
  - Actions ecosystem tests (checkout, setup-python, cache, artifacts)
  - Service container tests (Redis, Postgres, multiple services)
  - Production-like pipeline tests (Python CI, full multi-job pipeline)
- E2E test helpers (`test/e2e/helpers_test.go`)

### Changed
- Test pyramid now complete: 84 total test cases
  - Unit tests: 42 (v1.1.0)
  - Integration tests: 24 (v1.2.0)
  - E2E tests: 18 (v1.3.0)

## [1.2.0] - 2026-08-06

### Added
- Complete integration test coverage
  - 24 integration test cases across 7 test suites
  - Docker test infrastructure (`test/integration/helpers_test.go`)
  - Workspace copy tests
  - Python setup tests
  - Cache tests (save, restore, key isolation)
  - Artifact tests (upload, download, cross-job)
  - Service container tests (Redis, health checks, cleanup)
  - Parallel execution tests
  - Secrets masking tests

### Changed
- All integration tests require Docker daemon
- Tests automatically skip in short mode (`go test -short`)

## [1.1.0] - 2026-08-06

### Added
- Complete unit test coverage
  - 42 unit test cases across 5 test suites
  - Step execution tests (shell detection, env handling, conditions)
  - Workflow execution tests (job ordering, parallel execution, matrix)
  - setup-python action tests (input validation, version formats)
  - Expanded workspace and image selection tests

### Changed
- Minimal testability refactor in `steprunner.go` (execCommand mockability)
- Test coverage >80% on modified files

## [1.0.3] - 2026-08-05

### Fixed
- **Bug 1: Workspace root detection**
  - Fixed: Workspace was set to workflow file's directory instead of repo root
  - Now correctly detects git repo root (`.git/`) or `.github/` directory
  - Falls back to workflow directory only if no repo markers found
  - Fixes: Docker build fails, pip install fails, pytest fails
  
- **Bug 2: setup-python hybrid approach**
  - Fixed: `actions/setup-python` simulation only set env vars, didn't install Python
  - Now uses hybrid approach:
    * PRIMARY: Switch image to `python:<version>-slim`
    * FALLBACK: Auto-install `python3 + pip` in ubuntu container
  - Fixes: `pip: command not found` after setup-python step

### Added
- `internal/runner/workspace.go` with `FindRepoRoot()` function
- `findSetupPythonStep()` and `extractPythonVersion()` helpers
- Test fixtures for workspace and setup-python scenarios

## [1.0.2] - 2026-08-05

### Fixed
- Docker CLI not found in workflow steps
  - Auto-installs `docker-ce-cli` when docker commands detected
  - Fallback to `docker.io` package if `docker-ce-cli` unavailable
  - Skips installation for `docker:*` images

### Added
- `internal/runner/dockercli.go` with Docker CLI detection
- Auto-install logic similar to Python auto-install
- Test fixtures for Docker CLI scenarios

## [1.0.1] - 2026-08-04

### Fixed
- Python/pip not found on ubuntu images
  - Auto-installs `python3 + python3-pip + python3-venv` when pip/python commands detected
  - Removes PEP 668 `EXTERNALLY-MANAGED` marker for system-wide pip installs
  - Idempotent: checks if Python already installed before installing

### Added
- `internal/runner/python.go` with Python command detection
- Auto-install logic for Python environments
- Unit tests for Python detection and installation

## [1.0.0] - 2026-08-04

### Added
- Initial release of gacils (GitHub Actions CI Local Simulator)
- Core workflow execution engine
- Phase 0-11 implementation:
  - Workflow parsing and validation
  - Job execution with Docker containers
  - Step execution with shell detection
  - Expression interpolation (Phase 6A-6D)
  - Job dependencies (needs)
  - Matrix strategy expansion
  - Actions simulation (checkout, setup-python, cache, artifacts)
  - Service containers
  - Secrets masking
  - Parallel job execution
- Command-line interface with `run` command
- Basic test suite

[1.4.2]: https://github.com/0n6k4v-Coder/github-action-ci-local-simulator/releases/tag/v1.4.2
[1.4.1]: https://github.com/0n6k4v-Coder/github-action-ci-local-simulator/releases/tag/v1.4.1
[1.4.0]: https://github.com/0n6k4v-Coder/github-action-ci-local-simulator/releases/tag/v1.4.0
[1.3.1]: https://github.com/0n6k4v-Coder/github-action-ci-local-simulator/releases/tag/v1.3.1
[1.3.0]: https://github.com/0n6k4v-Coder/github-action-ci-local-simulator/releases/tag/v1.3.0
[1.2.0]: https://github.com/0n6k4v-Coder/github-action-ci-local-simulator/releases/tag/v1.2.0
[1.1.0]: https://github.com/0n6k4v-Coder/github-action-ci-local-simulator/releases/tag/v1.1.0
[1.0.3]: https://github.com/0n6k4v-Coder/github-action-ci-local-simulator/releases/tag/v1.0.3
[1.0.2]: https://github.com/0n6k4v-Coder/github-action-ci-local-simulator/releases/tag/v1.0.2
[1.0.1]: https://github.com/0n6k4v-Coder/github-action-ci-local-simulator/releases/tag/v1.0.1
[1.0.0]: https://github.com/0n6k4v-Coder/github-action-ci-local-simulator/releases/tag/v1.0.0
