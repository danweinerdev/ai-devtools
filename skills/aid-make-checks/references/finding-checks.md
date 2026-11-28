# Finding the checks

A task's checks are the project's own commands, taken from what the repository already says about how it is tested and linted. Read in this order and stop at the first evidence that settles the command:

1. **Test configuration.** A runner's own config names the runner, its test paths, and often its command: `pytest.ini`, `pyproject.toml` `[tool.pytest.ini_options]`, a `tox.ini` containing a `[pytest]` section, `jest.config.*`, `vitest.config.*`, `.mocharc.*`, `.rspec`, `CMakeLists.txt` with CTest, a Gradle or Maven test task.
2. **Dependency manifests.** A declared test or lint dependency is strong evidence of intent: `pyproject.toml`, `requirements*.txt`, `package.json`, `go.mod`, `Cargo.toml`, `pom.xml`, `build.gradle(.kts)`, `*.csproj`, `Gemfile`. A lockfile also says which package manager runs the scripts (`package-lock.json` → npm, `pnpm-lock.yaml` → pnpm, `yarn.lock` → yarn, `bun.lock*` → bun).
3. **Build system.** A `Makefile`, `justfile`, a `tox.ini` without a `[pytest]` section, CI workflow, or build script that already runs the tests shows the command the project trusts, including any flags or working directory it requires.
4. **Imports.** Test and source imports (`import pytest`, `import { describe } from "vitest"`, `"testing"`, `#[cfg(test)]`, `org.junit`, `Xunit`) confirm a runner when the files above are missing or silent. Imports alone are the weakest evidence: they show what a file uses, not how the project runs it.

**Ask, don't guess.** When the evidence doesn't settle a command — two runners configured, a script that calls something unrecognisable, no test configuration at all, or a manifest that lists a framework nobody invokes — the orchestrator asks the user. A builder that hits an unsettled command stops and reports it; it doesn't choose one. Don't fall back to a language default, don't turn a low-confidence import into a command, and don't invent flags. Record the answer as the check; if the question blocks the plan, ask it now (aid-think-clarify), otherwise it waits in the state record (aid-state).

## Test commands

| Marker (evidence) | Run the tests | Narrow to one test |
|---|---|---|
| `pytest.ini`, `pyproject.toml` `[tool.pytest.ini_options]`, `tox.ini` with `[pytest]`, pytest dependency | `python -m pytest` | `python -m pytest tests/test_foo.py::test_name` |
| `unittest` classes, no pytest configuration or dependency | `python -m unittest discover` | `python -m unittest tests.test_foo.TestClass.test_name` |
| `tox.ini` without `[pytest]`, tox environments | `tox -e <env>` | `tox -e <env> -- tests/test_foo.py::test_name` |
| `package.json` `scripts.test`, `jest.config.*`, jest dependency | `npm test` (or the lockfile's package manager) or `npx jest`; if `scripts.test` starts a watcher, use the run-once form (`npx jest --watchAll=false`, or on Unix `env CI=true npm test`) | `npx jest path/to/foo.test.js -t "test name"` |
| `vitest.config.*`, vitest dependency | `npx vitest run` | `npx vitest run path/to/foo.test.ts -t "test name"` |
| `.mocharc.*`, mocha dependency | `npx mocha` | `npx mocha path/to/foo.test.js --grep "test name"` |
| `go.mod` | `go test ./...` | `go test ./pkg/name -run "^TestName$"` |
| `Cargo.toml` | `cargo test` | `cargo test test_name`, or `cargo test --test integration_name` |
| `pom.xml` | `mvn test` | `mvn -Dtest=ClassName#method test` |
| `build.gradle`, `build.gradle.kts`, `./gradlew` | `./gradlew test` | `./gradlew test --tests "com.example.ClassName.method"` |
| `*.csproj`, `*.sln` | `dotnet test` | `dotnet test --filter "FullyQualifiedName~Namespace.ClassName.Method"` |
| `CMakeLists.txt` with CTest | `ctest --test-dir <build-dir> --output-on-failure` | `ctest --test-dir <build-dir> -R "^TestName$" --output-on-failure` |
| `Gemfile` with RSpec, `.rspec` | `bundle exec rspec` | `bundle exec rspec spec/foo_spec.rb:42` |
| `Gemfile` with Minitest, `test/` | `bundle exec rake test` | `bundle exec ruby -Itest test/foo_test.rb -n test_name` |
| Rails app (`bin/rails`, `test/`) | `bin/rails test` | `bin/rails test test/foo_test.rb:42` |

**Quote a filter in double quotes.** On Windows a `'` outside double quotes at the start or end of a word, or of the value after `=`, makes the check invalid, since single quotes are ordinary characters there, so a single-quoted filter (`-k 'a and b'`, `-run='X'`) is Unix-only. Double quotes read the same on both platforms as long as the value has no `$(`, backtick or backslash; anything else in it needs each platform's own escaping, so keep the filter to the test's name.

If the check needs a build first, that's a second check: one program and its arguments each, the build listed first because a task's checks run in order (`cmake --build build`, then `ctest --test-dir build --output-on-failure`). A shell operator is refused in a check, so `&&`, a pipe, and a redirect can't join them (aid-graph). Keep every check non-interactive.

If a check needs an environment variable, a `NAME=value` prefix isn't available — a leading assignment makes the graph invalid (aid-graph). Use the runner's own flag where it has one, or on Unix start the program through `env`, as in `env CI=true npm test`.

## A check that selects tests must fail when it selects none

Narrowing to the test the task wrote is what makes a check prove exactly that behaviour, but a filter that matches nothing exits 0 in many runners, so a check that no longer names a real test would still pass. Use the runner's own option where there is one; where there isn't, red-first is the guard (aid-make-verify): a check that ran nothing can't be seen to fail, and that is what catches it.

| Runner | No match does this | What to do |
|---|---|---|
| cargo-nextest | exits 4, so the check fails | `--no-tests=fail`; it is the default from nextest 0.9.85, so pass it explicitly for older versions |
| `cargo test` | exits 0 ("0 passed; 0 failed; … N filtered out") | no option; keep the filter exact and rely on red-first |
| `go test` | exits 0 ("no tests to run") | no option; name one test exactly with `-run "^TestName$"` and rely on red-first |
| pytest | exits 5, no tests collected, so the check fails already | nothing to add |
| jest | fails when no test file matches the pattern | nothing to add; never pass `--passWithNoTests` |
| vitest | fails, since `passWithNoTests` defaults to false | nothing to add; never set it true |

A name filter inside a file that was found (`jest -t`, `vitest -t`, mocha's `--grep`) isn't covered by these options: red-first is the guard for those too.

## Lint and type checks

Use only the check-only form. A lint command that rewrites files is not a check: it can turn a failure into a pass and leave an edit the brief didn't ask for.

| Tool | Check command |
|---|---|
| ruff | `ruff check --no-fix .` (never `ruff check --fix`; config may set `fix = true`) |
| flake8 | `flake8 .` |
| mypy | `mypy .` |
| ESLint | `npx eslint .` (never `--fix`) |
| TypeScript | `npx tsc --noEmit` |
| go vet | `go vet ./...` |
| staticcheck | `staticcheck ./...` when the project configures or runs it |
| Clippy | `cargo clippy` (never `--fix`); add `-- -D warnings` only when the project's config or CI already does |
| Maven checks | the task the build configures, e.g. `mvn -q checkstyle:check` or `mvn verify` |
| Gradle checks | `./gradlew check` |
| .NET build/format | `dotnet build`; `dotnet format --verify-no-changes` when the project configures it |
| C/C++ compiler warnings | the project's configured build with its warning flags; `clang-tidy` when configured |
| RuboCop | `bundle exec rubocop` (never `-a` or `-A`) |

Never add `--watch`, an interactive prompt, or anything that swallows the exit code: a check is one program and its verdict is its exit code, and a shell operator like `|| true` or a pipe is refused outright (aid-graph). If the project's lint command writes files, record the check-only variant; if there isn't one, the orchestrator asks the user.

## One named check where practical

The task graph runs each check for ten minutes and keeps it attached to the task for the whole feature, so prefer the test written for this task over the whole suite: one file, one test name. The full rules, including why `.aid/<name>/tasks.json` is code, are in [aid-graph](../../aid-graph/SKILL.md).
