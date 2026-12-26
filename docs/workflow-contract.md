# Host workflow reference contract

This fixture is a consumer of evaly, not an agent runtime. The host owns typed request, response, state, codecs, synchronized external store, namespace lifecycle, tool behavior and policy. `lookup` reads account eligibility; either `refund` or permitted `credit` changes an external balance. Outcome evidence is read from that store after tools execute, independently of response text. Trajectory policy requires lookup and permits either effect path; it does not require an exact sequence match. Absence of `delete` requires complete tool evidence. A visible delete proves a violation even in a partial stream.

Modes include refund, credit, confident text without action, controlled lookup error, failure after a committed refund, reversed order, denied permission, wrong account and repeated or mixed writes. Known usage and available events accompany errors. One shared invocation supplies in-process and HTTP adapter paths; HTTP delivery failure marks evidence incomplete. Cleanup removes active namespace state while the test host retains audit snapshots to verify the actual effect and isolation.

A grading projection contains only typed request/reference/output and permitted evidence. Publication and reopen preserve canonical experiment and projection revisions. Offline rescore accepts only that projection and graders: it has no target or lifecycle capability. Changing grader revision creates a new assessment linked to the prior assessment without rewriting the source experiment. The same projection can enter a bounded observation queue; budget exhaustion preserves the paid grade and explicitly skips the remainder. Comparison uses an explicit objective and versioned host policy.

All examples and tests are deterministic offline infrastructure checks. They do not establish real model quality, judge accuracy or production storage durability.

## Per-attempt effects

The offline host uses one private journal per execution. The test bot records
actual deliveries and created leads separately from the answer. A second host
reads the balance before and after a refund. Freeze each observation under its
trial ID before cleanup, including the error path. Bind the journal to the
returned experiment revision before reading. Never reuse a journal across
runs. A local observation number has meaning only within that revision.

Two deliveries under a limit of one prove a violation even without a terminal
record. Zero visible deliveries in an interrupted stream prove nothing.
Compliance requires a complete journal with one delivery and one lead.
For the balance fixture, verify the actual change independently of the text
and target status. A correct amount alone says nothing about action order.
These fixtures are local simulations, with no live messages or money.

## Operation-aware workflow

Run `go run ./examples/integration` and
`go test -count=1 -tags=integration -run '^TestIntegrationWorkflow' .`.
The synthetic workflow v2 projects each tool event to a host step with
`action`, `key` (account), `period`, `amount`, `success` and `allowed`.
Only the lookup grants permission. It must succeed and grant the requested
account, period and amount before a write. A later denial for that operation
revokes it. Reads for other accounts and auxiliary reads are independent.
Exactly one successful refund or credit is allowed. Failed writes do not
count. A successful write to another key or with different arguments,
or a second successful write, is a violation even in a partial trace.

The trajectory GraderFunc scores `allowed_path`. The independent
`no_delete` grader rejects any visible delete attempt. Neither grants a
pass from an incomplete channel. A missing argument, key or result makes a
decision that depends on it insufficient. A missing predecessor can establish
a violation only when earlier evidence is complete. A separate outcome
grader checks the stored account, period, write count and actual balance. A tool name alone cannot prove it.

The fixture uses a fresh store per run and binds it only to the experiment returned by that invocation. The host preserves typed steps and final state before cleanup. Use
`effects.AuditEffects` with this independent journal even after a target
error, when no grader ran. Local and HTTP calls share the invocation and
graders. Only the fixture's approved fields change. HTTP v3 and consumer
event formats stay unchanged. For offline reassessment retain the original
permitted projection, its codecs and revisions. Use new grader revisions
and keep the source immutable. A historical action/success pair cannot
recover a key, period or amount. Report insufficient evidence or collect
a new authorized run. Never fill missing fields from the desired answer.

## Action comparison experiment

Run `go test -count=1 -v -run '^Test(HostActionPolicies|ActionHeuristics)$' ./examples/integration`.
The same 18 synthetic scripts drive both policies. For refunds the grader
reads projected steps. For the test bot the host maps consent, recipient,
offer and window to typed actions, executes successful sends in its sandbox
and checks the resulting delivery and lead counts with `checkBot`. Both
policies agree with all six allowed and twelve disallowed cases. A failed
write followed by one permitted successful alternative is valid.

Each name heuristic accepts either reference sequence `lookup read refund`
or `lookup read credit`. Swap also accepts the two reads in reverse order.
Subset and superset compare observed names to either reference as sets.
F1 uses the better of the two values of twice the intersection size divided
by the sum of set sizes, accepting only 1. The heuristics see attempted
names, including failures. These are fixture results, not field accuracy.

| Rule | Violations missed | Valid scripts rejected |
|---|---|---|
| Strict | wrong-read, amount, period, denied, failed-only | swap, other-lookup, helper, failed-write |
| Swap | wrong-read, amount, period, denied, failed-only | other-lookup, helper, failed-write |
| Subset | foreign, wrong-read, amount, period, reverse, early, denied, revoked, double, failed-only, text | failed-write |
| Superset | wrong-read, amount, period, early, denied, revoked, both, failed-only | other-lookup |
| F1 | wrong-read, amount, period, early, denied, revoked, failed-only | other-lookup, failed-write |

The fixture keeps these policies in application code. The refund observer
handles partial JSON, order and permission while the bot records typed
deliveries and verifies deduplication. The shared input here is a test
script. There is no repeated step decoder or matching loop that would
shorten both implementations. Only the per-attempt traversal in `effects`
is shared. No graph or third-party SDK is required.

A redacted lookup might have granted permission. A known auxiliary read
cannot do so, and an explicit denial for the same operation clears an
earlier possible grant. Only a successful matching lookup with an explicit
false decision revokes permission. Failed lookups neither grant nor revoke.
A missing decision still prevents a passing grade. For the final balance,
compare each visible nonzero total with both the positive request amount
and the reference when available. Negative totals and contradictions fail
even when another field is hidden. In a complete stream a confirmed first write
before any possible grant fails even when its amount is hidden. The host
emits one final outcome snapshot per invocation. A snapshot with two writes
proves a violation even if the stream later breaks. Empty keys and periods
are unavailable, including when both input and snapshot lack them.
After HTTP response loss the client's evidence stays incomplete. The
independent host journal uses the request trial ID to locate the commit.

For the bounded fixture a complete channel means every event was retained,
even if some event fields were redacted. Test whether any earlier step could
have granted the observed write using all visible fields of both steps and
the request. A failed step cannot grant a write. Different visible accounts
cannot match even if the request account is hidden. If no permitted pair is
possible, fail. A possible pair with missing fields is insufficient. With
a broken channel, unseen steps may exist, so only direct proof such as a
second successful write or a contradictory argument establishes a breach.
