# Agent Guidelines

Follow the [Google Go Style Guide](https://google.github.io/styleguide/go/) ([Decisions](https://google.github.io/styleguide/go/decisions) and [Best Practices](https://google.github.io/styleguide/go/best-practices)) when writing both implementation code and tests in this repository.

## Implementation

- **Clarity & simplicity**: Prefer clear, readable code over cleverness. Avoid premature abstractions and unnecessary external dependencies.
- **Naming**: Use concise, idiomatic Go names (`MixedCaps` / `mixedCaps`, no underscores in identifiers, initialisms in consistent case like `URL`, `ID`, `CWD`, `JJ`). Avoid stuttering with package names.
- **Error handling**: Return errors explicitly, wrap with `%w` where callers may inspect them, and compare sentinel/typed errors with `errors.Is` / `errors.As`. Never ignore errors silently.
- **Resource cleanup**: Close files and other resources promptly (`defer f.Close()`).
- **Concurrency**: Keep goroutine lifetimes clear and avoid shared-variable races (run `go test -race ./...` when touching concurrent code).
- **Comments**: Document exported types, functions, and sentinel errors with complete sentences starting with the symbol name.

## Tests

- **No assertion libraries**: Use plain `if` checks with `t.Errorf` / `t.Fatalf`. Use `slices.Equal` or `github.com/google/go-cmp/cmp` (`cmp.Diff`) for comparing slices, maps, and structs.
- **`got` before `want`**: Format failure messages as `Func(inputs) = got, want want` (e.g., `t.Errorf("got.RepoPath() = %q, want %q", got.RepoPath(), want)`). Include enough context so failures can be diagnosed from logs alone.
- **Prefer `t.Errorf` over `t.Fatalf` ("keep going")**: Use `t.Errorf` for independent assertions so a single run reports all mismatches. Reserve `t.Fatalf` for setup failures or guards where continuing would panic (e.g., dereferencing a `nil` pointer). Never call `t.Fatal` from a non-test goroutine.
- **Naming**: Use `Test<Func>`, `Test<Type>_<Method>`, or `Test<Func>_<Scenario>`.
- **Table-driven tests**: Group cases that share setup and assertions into a `tests := []struct{ name string; ... }` slice executed with `t.Run(tc.name, ...)`. Split into separate test functions when cases diverge significantly.
- **Test helpers & isolation**: Call `t.Helper()` at the start of helper functions. Use `t.TempDir()`, `t.Setenv()`, `t.Chdir()`, and `t.Cleanup()` to keep tests isolated and self-cleaning.
- **Error assertions**: Check sentinel errors or error types with `errors.Is` / `errors.As` rather than matching `err.Error()` strings.
