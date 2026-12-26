# Runnable end-to-end quickstart

Copy [quickstart_test.go](../quickstart_test.go) in full. Its `ExampleRun`
uses Go 1.27.5, the standard library and evaly. Start in an empty directory
with that file. The published minimum for this example is v0.4.3.

```sh
export GOWORK=off
go mod init example.invalid/first
go get github.com/skosovsky/evaly@v0.4.3
go test -count=1 -v -run '^ExampleRun$' .
```

For a new release select its tag in the same command. In the evaly checkout
run only the test command. Go verifies all three lines.

```text
quality pass: true
health pass: true
gate pass: true
```

1. Seal a typed integer dataset with an explicit reference and stock codecs.
2. Supply lifecycle prepare/reset/cleanup and a typed target, with stable revisions.
3. Capture an operation event through a policy that retains no payload. The host
   deliberately permits the integer input/output/reference in its projection.
4. Grade the fresh permitted view using an exact assertion.
5. Run one bounded trial and inspect its retained result.
6. Apply an explicit host gate requiring scored quality, healthy target/cleanup,
   complete relevant evidence and no accounting error.

For this one-attempt calculation the host expects exactly one `operation`.
`CompleteFor` checks coverage. Even a complete stream may be empty. Check the
event itself too. Removing the event leaves quality and health true but
makes the gate false. For a target with external effects check the host
journal for forbidden actions on every attempt.

Changing the target to produce a wrong result fails quality; a successful run is
not itself a quality pass. This simple host gate does not authorize deployment or
prove live provider accuracy.

## Inside the repository

Examples importing `internal/fixtures` use private helpers. Run them in the
checkout. For an external application use your own input, output, reference,
fixture types and codecs as in the portable example.

For baseline/candidate thresholds and case-level
uncertainty use Compare with an explicit Objective/GatePolicy, demonstrated by
the existing [calculation example](../examples/calculation/main.go). Stateful
effects and offline/online assessments are covered by the existing
[integration example](../examples/integration/main.go).
