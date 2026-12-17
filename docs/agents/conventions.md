# Conventions: Agent Checklist

Read [Code Conventions](../dev/conventions.md) first. Before calling a change
finished:

- No `fmt.Errorf` in the changed files: errors come from `pkg/errors`.
- Logging goes through `pkg/logging`, never `fmt.Print*` or `log.Print*`. Fix a
  `forbidigo` finding by logging, or for a CLI result by writing to
  `cmd.OutOrStdout()`, not with `//nolint`.
  No raw state values, payloads, private keys or credentials in log lines or
  error messages; use a hash (`logging.SHA256Base64`), a length, or an
  identifier, and only the length for a short or guessable value
  ([Logging & monitoring](../dev/conventions.md#logging--monitoring)).
  Pick the level by the [log level policy](../dev/conventions.md#log-levels). A
  change to what operators see (logger names, `/logspec`, the JSON fields)
  updates [Logging](../platform/view/services/logging.md). After moving a
  package, run `go test ./internal/layout -run TestDerivedNames`.
- Handle an error or return it, not both: do not log an error and then return it
  ([Logging & monitoring](../dev/conventions.md#logging--monitoring)).
- A function that does I/O, blocks, or calls something that takes a context
  takes `ctx context.Context` first: never `nil`, never an option, no
  `Foo`/`FooWithContext` pair, and no `context.Background()` where a caller's
  context is at hand. Getters, builder options, pure computation, constructors
  without I/O and `Sign` take none
  ([Contexts](../dev/conventions.md#contexts)). `forbidigo` rejects
  `context.Background()` and `context.TODO()` in framework code; do not add a
  `//nolint:forbidigo` where a caller's context can be threaded through.
- Every new exported identifier has a Godoc comment
  ([Conventions → Godoc](../dev/conventions.md#godoc)).
- New code follows the [naming rules](../dev/conventions.md#naming). An
  existing name that breaks them changes only in the issue that tracks it, never
  as a side change in an unrelated PR.
- New exported signatures of public packages follow
  [Parameters](../dev/conventions.md#parameters) and
  [Results](../dev/conventions.md#results). Existing signatures that break
  Parameters are listed in `internal/layout/testdata/parameter-exceptions.txt`,
  which only shrinks; never add a line for new code.
- A commit that renames a type renames the values, fields and receivers named
  after it
  ([Values, fields and receivers](../dev/conventions.md#values-fields-and-receivers)).
- A configuration key added, renamed or removed is updated in
  `docs/configuration.md` and in the reference test of the component that reads
  it, in the same commit; run that test (`TestReferenceConfiguration` in
  `platform/view/services/config`, `internal/fabric/config` or
  `internal/chaguar/committer/config`).
- A schema change is a new `migrate.Step`; a released step is never edited,
  reordered or removed.
- A new step that rewrites or deletes rows of a table that grows without bound
  comes with a Postgres benchmark over one million rows. Above 30 seconds it
  needs batches, which `migrate.Step` does not offer
  ([Rewriting a large table](../platform/view/services/schema-versioning.md#rewriting-a-large-table)).
- A proto change only adds fields; run `make buf-breaking`.
- A signature by an identity named in a message counts only after
  `endpoint.Service.IsBoundTo(ctx, named, expected)` holds and it verifies with
  `LookupVerifier`; a successful `GetResolver` is no such check, it also matches
  names and addresses
  ([Signatures by an identity named in a message](../platform/view/programming-model.md#signatures-by-an-identity-named-in-a-message)).
- `make checks` passes.
- Changed Markdown passes `make docs-lint`. Wrap new and edited paragraphs at 80
  columns yourself, since `make docs-lint-fix` does not wrap. Never write "here"
  as link text. Before running `docs-lint-fix`, indent a code block that sits
  between ordered list items into its item, or the fix renumbers every item `1.`
  ([Markdown style](../dev/documentation.md#markdown-style)). Formatters that
  reflow prose, such as prettier, join an alert marker (`> [!NOTE]`) with its
  text; run `make docs-lint-fix` after them.
- The documentation is updated in the same commit, in the place
  [Writing Documentation](../dev/documentation.md#where-documentation-goes)
  names. Never put an explanation only in `AGENTS.md` or `docs/agents/`.
