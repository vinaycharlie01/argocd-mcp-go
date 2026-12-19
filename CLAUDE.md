# argocd-mcp-go

## Go development

Before any Go coding, review, debugging, troubleshooting, or setup task, load the `samber/cc-skills-golang@golang-how-to` skill first — it routes to whichever other Go skills the task needs.

## Required Go skills

Load skills **explicitly** with the Skill tool at the start of every Go task, **before** analyzing or changing code. Do not rely on automatic skill triggering. In the first reply, name the skills loaded. In Claude Code the Skill tool names them `cc-skills-golang:<name>`, e.g. `cc-skills-golang:golang-error-handling`. Apply their guidelines through analysis, design, implementation and testing.

The following Go skills from `samber/cc-skills-golang` MUST always be applied when working on this project. Load them at the start of every Go-related task, regardless of whether the user explicitly mentions them.

- `samber/cc-skills-golang@golang-code-style`
- `samber/cc-skills-golang@golang-naming`
- `samber/cc-skills-golang@golang-error-handling` (tool errors go through `toolkit.Wrap` / `toolkit.Invalid`)
- `samber/cc-skills-golang@golang-safety`
- `samber/cc-skills-golang@golang-security` (bearer token, TLS options, untrusted tool input)
- `samber/cc-skills-golang@golang-testing` (stdlib `testing` only; no testify)
- `samber/cc-skills-golang@golang-context` (every Argo CD call takes `ctx`)
- `samber/cc-skills-golang@golang-design-patterns`
- `samber/cc-skills-golang@golang-structs-interfaces`
- `samber/cc-skills-golang@golang-documentation`
- `samber/cc-skills-golang@golang-lint`
- `samber/cc-skills-golang@golang-modernize` (module targets Go 1.27)

Also load these when the task calls for them:

| Task | Skill |
| --- | --- |
| Restructuring existing code | `golang-refactoring` |
| Bug, panic or unexpected behaviour | `golang-troubleshooting` |
| Speed or memory work (measure first) | `golang-benchmark`, then `golang-performance` |
| `.github/workflows/ci.yml` or `.goreleaser.yaml` | `golang-continuous-integration` |
| `go.mod` changes or a new dependency | `golang-dependency-management`, `golang-pkg-go-dev` |
| Adding goroutines, channels or locks | `golang-concurrency` |
| Symbol navigation without Serena | `golang-gopls` |

Not relevant to this codebase; don't load them: testify, database, cobra, viper, gRPC, GraphQL, the DI libraries and the samber/* libraries.

Match the existing conventions of the package being changed (e.g. `sort.Slice` is used throughout `internal/tools/argocd`). Keep designs simple: flat layout, consumer-side `API` interface, explicit constructors; no new layers without a real need.

## Serena (code navigation, editing and project memory)

This project is configured for the Serena MCP server (`.serena/project.yml`, Go language server). When Serena's tools are available, use them:

- **Start of a session:** activate the project if needed, then list Serena memories and read `mem:core` (the root of the memory graph) before exploring the code.
- **Navigation:** prefer Serena's symbolic tools (`get_symbols_overview`, `find_symbol`, `find_referencing_symbols`) over reading whole files or grepping. Read only the symbol bodies you need.
- **Edits:** use symbol-level edits (`replace_symbol_body`, `insert_after_symbol`, `insert_before_symbol`) and Serena's rename for renames across the codebase. Use plain file edits for small changes inside a function, or for non-Go files.
- **Memory:** follow `.serena/memories/memory_maintenance.md`: dense notes, references written as `mem:<path>`, and only stable, non-obvious project conventions. Keep `mem:core` pointing at the topic memories.
- If Serena is not connected, fall back to gopls (`samber/cc-skills-golang@golang-gopls`) and the normal file tools.

## Checks

Before finishing a Go change, all of these must pass:

```sh
gofmt -l .                 # must print nothing
go vet ./...
go test -race ./...
golangci-lint run ./...    # config: .golangci.yml (v2)
```

The gosec G402 finding on `InsecureSkipVerify` in `internal/clients/argocd/client.go` is intentional (user opt-in flag).
