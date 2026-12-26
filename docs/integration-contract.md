# Integration contract

Task 05 authority: `.cursor/task/05-integration-and-acceptance.md`. This contract
composes existing typed ports; it adds no agent runtime or production scheduler.

The concrete host fixture is specified in [workflow contract](workflow-contract.md).

## Host reference fixture

The host owns typed workflow input, output, state and an external outcome store.
Each lifecycle handle has an isolated namespace; reset establishes a clean state
and cleanup removes it. A common host invocation performs lookup and a refund or
credit action, records tool events and snapshots the actual external outcome. A
confident answer without the action fails outcome grading. A permitted credit path
may pass without matching a single exact tool sequence. A controlled lookup error
is distinct from a failure after a committed refund.

The in-process target and local HTTP handler execute this same host invocation.
Tests compare statuses, usage, retained action/outcome evidence and grades rather
than timestamps, transport metadata or hashes from distinct executions. Target
failure retains paid usage and delivered effects. Undelivered evidence is marked
incomplete; absence assertions cannot pass from a disconnected stream. Lifecycle
isolation, budget exhaustion and cancellation are checked with observable dispatch
counts and state, not inferred from response text.

## Artifact and assessment lineage

Publish experiments and permitted saved views, close/reopen the filesystem store,
then restore with declared host codecs. Offline re-score receives saved views and
grader ports only: no target, tools or lifecycle capability is supplied. A grader
revision change creates a new assessment with explicit parent revision; the old
experiment and its verdict remain immutable. Online partial assessment records
completed work, usage, planned/skipped graders and reasons. Baseline/candidate
comparison receives an explicit objective and gate.

## Failure conformance and CLI

Failure conformance is parameterized by host factories that produce partial work
and an error. Suites must inspect delivered usage/evidence/results and cancellation
without requiring this fixture's domain types. Target, grader/pair judge, evidence,
export and proposal each have executable reference cases.

The [CLI contract](cli-contract.md) specifies the policy JSON and flags.
CLI policy is explicit, versioned and limited to supported assertion or numeric
reference objectives. Arbitrary Go callbacks cannot be serialized into executable
JSON policy. Unsupported objectives and versions fail before comparison. Reports
retain trial/case/revision/seed and host metadata, and must not invent calculation
fixture replay commands for artifacts produced by another target. Exit codes are
0 pass, 1 quality fail, 2 inconclusive and 3 invalid/infrastructure/usage.

## Limits

All examples run without credentials using scripted local ports. They establish
behavior of the infrastructure contract, not real model quality, injection immunity,
exactly-once external effects or production durability. Live testing is separately
opt-in and documented in [live integration](live-integration.md).

## Optional streaming recipes

[Composition contract](composition-contract.md) defines completed streaming targets,
separate trusted judge instructions, explicit accounting conversion, conservative
capture and per-result export. The executable consumer lives in
`integrations/recipes`; core does not import its dependencies.

## Effect audit

`AuditEffects(ctx, experiment, check)` visits every entry of
`experiment.Record().Trials` in order. Each row identifies the experiment
revision, trial ID, case ID, repeat and attempt. A trial without `running`
in States is `not_run`, including preparation retries. The callback receives
the context and key only for dispatched trials, even after a target error.
It reads a host snapshot, never a grading projection. No rescore, target
or grader is needed. Use a fresh audit context after execution cancellation.

The other outcomes are `compliant`, `violation` and `unknown`. A positive
finding needs a nonzero reference to an approved journal entry. Partial
observations can prove a breach but cannot prove absence. A read error,
missing reference, invalid response or cancelled audit leaves an unknown row.
Preserve the remaining coordinates. Use fixed reason codes and opaque local
observation numbers. Keep error messages and payloads out of rows. The host
must authorize identifiers and references before sharing them.

The example requires two distinct quality checks with full coverage, healthy
execution, complete required observations and compliance on every dispatched
trial of both experiments. Unknown outcomes block admission. A setup failure
is a health failure even if a retry succeeds. Neither the experiment wire
format nor comparison semantics change.

Use the optional [effects package](../effects/audit.go) with a host-owned
`effects.Check` returning an `effects.Finding` and an error. Check the error
from the audit before considering admission. An invalid experiment or nil
check returns `ErrInvalid` without rows. An interrupted audit returns its rows
and the context error. Read failures return an unknown row and allow later
observations to be read. A host must key the journal at capture time within
a unique run namespace, bind it when that execution seals and retain it for
as long as the references are needed. The example uses only in-memory data
from the same invocation. Never bind an unrelated journal by trial ID alone.

For a portable test, copy [admission.go](../examples/integration/admission.go),
[hosts.go](../examples/integration/hosts.go), [journals.go](../examples/integration/journals.go)
and [effects_test.go](../examples/integration/effects_test.go) into an empty
directory. With v0.5.0 available in your module proxy, run the following.
The test matrix uses a local candidate ZIP before publication.

```sh
export GOWORK=off
go mod init example.invalid/audit
go get github.com/skosovsky/evaly@v0.5.0
go test -race -count=1 -v .
```

Both observers used the same 25-line traversal, with 24 identical lines
after the signature. Counting nonblank Go lines excluding comments, the
bot's policy and private traversal took 37 lines, the balance observer's
34. Their policies still take 12 and 9 lines. Sharing the traversal brings
the combined total from 71 to 46, including the 25 shared lines once.
The count excludes journal storage, fixtures and tests. This is why only
the traversal and its result contract live in the optional package.

`executePair` gives each journal a separate one-second audit window detached
from run cancellation. It retains both snapshots and both row sets even when
execution was cancelled, then returns the cancellation or audit error. The
host must inspect that partial report and deny admission. Before accepting
any row, `side.ready` resolves its key and reference against its own snapshot
and checks the observed value again.
