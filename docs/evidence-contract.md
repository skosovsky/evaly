# Evidence references and export delivery contract

Reference admissibility is a syntactic and bounded credential check, distinct
from permission to retain a value. Capture defaults to dropping references and
payload. The host policy classifies allowed references and nested payload values;
the host projection classifies domain input, output and reference values.

Nonempty artifact IDs and URI references, including non-HTTP schemes and opaque
URIs, are supported. Invalid UTF-8, whitespace, control characters, malformed percent escapes,
userinfo and literal fragment delimiters are rejected. Fragments are prohibited
entirely, including an empty fragment, to avoid a second unchecked credential
channel. HTTP and HTTPS URIs require a host and cannot use opaque syntax.
Query parsing must succeed without discarded parameters. Decoded query names
containing token, secret, key, password, passwd, credential, authorization or
signature, and the names auth, pwd and sig, are rejected case-insensitively.
This bounded check does not discover arbitrary secrets in paths, opaque values,
unrecognized query names or domain payloads. Host retention authorization remains
necessary even when syntax passes.

The same check applies after policy projection, when validating restored evidence,
and when validating grade references. Rejections use contract errors and fixed
diagnostic codes; they do not include the rejected reference or sink error text.
These corrections enforce the existing evidence-v1 privacy invariant; they do
not add a new evidence layout or legacy reader. Outcome references have exactly
one retention path: policy-controlled evidence events. TargetResult contains
only the typed output and usage.

Export preserves the source artifact and separates delivery from quality verdict.
Delivery State is delivered or failed. Failed Reason is one of invalid, conflict,
unsupported, cancelled, delivery_failure; a delivered result has no Reason.
Reasons classify errors returned by sinks with errors.Is: invalid/corrupt/unsealed
contracts are invalid, identity conflicts are conflict, unsupported mappings are
unsupported, context cancellation/deadlines are cancelled, and all other failures
are delivery_failure. A cancelled context prevents dispatch. Sink capability and
artifact validation happen before delivery; typed-nil sinks are invalid. The sink
receives a detached artifact copy, so mutation cannot change the caller's artifact.
Deduplication semantics and stable observation ID are retained across attempts.
MemoryExport's configured failure represents delivery_failure, while an ID reused
with different content returns conflict. Evaly performs no retry or outbox work;
the host decides whether and when each class merits another attempt.

Delivery is an in-process service result, not a registered persisted artifact
kind. The fixed reason codes replace the previous lossy sink_unavailable code
without an alias. Evidence and grade reference changes reject previously accepted
malformed or credential-bearing values; backward compatibility is not provided.

Optional composition adapters must explicitly propagate source completeness,
sampling and terminal capture failures through `EvidenceSink.MarkIncomplete`.
Contiguous local events alone do not establish full source coverage. See the
[composition contract](composition-contract.md). Artifact retention and export
projection are separate mandatory host decisions.

## From DraftFromScenario to a reviewed observation

DraftFromScenario retains a discovered trajectory. For a saved observation
use a separate host projection. Run `go test -race -v ./examples/quality`
from the checkout. The finance fixture joins a permitted follow-up observation
to a case in the channel report. It is an additional host record, not the
dialogue's original target output. Treat the project owner, frozen list of
permitted observation revisions and reviewer as independent authorities.

Pin the project, source version, page limit, codec identities and report
revision before the first read. Validate every page and every reference
before decoding via SavedView.View. Require the host binding to the exact
observation, saved revision and case revision. Reject a missing or foreign
revision, changed scope or codec, invalid pagination or cancellation. Discard
partial drafts on failure. Source paging ends before sealing. CaseAt only
decodes a selected case in an already sealed local snapshot.

Select a pair when the loss reaches the fixed positive threshold (one point
here). Loss is baseline minus candidate for higher and the reverse for lower.
Pin direction and report revision. Never read unavailable differences as zero.
Record the rule, sampling parameters, approved opaque observation ID,
source revisions and codec versions. Copy only the authorized month and sheet
revision. Drop nested personal fields, traces, internal links, prior references
and answer text. Within the project use month plus sheet revision as the
deduplication key. Accept identical replays. A different observation under
the same key requires review and stops the entire import.

Count every authorized source row, then distinguish excluded, duplicate and
unique rows. The two copies of the erroneous +2000 payroll contribution and
one improved dialogue should give three permitted rows, one exclusion, one
duplicate and one draft. Never seal a generated case before review. Start
with no reference and LabelValidated false. A simulated human confirmation
bound to that draft checks independent plan and actual payroll, 20000 minus
22000 kopecks. Only then append one approved case to a new dataset with
ParentRevision set to the old dataset. Keep the earlier snapshot unchanged.

Use three standalone runs to isolate the dataset change. Compare accepts
two runs on the parent (one call each) and rejects the same comparison
when the second run uses the expanded dataset (two calls). Run both isolated targets
again with RunPaired on the new snapshot. Reassessment instead keeps the same
corpus and answers and invokes no target. Keep project authorization, labels,
selection, deduplication and service scheduling outside evaly. Dataset,
observation, view and scenario formats stay unchanged.

### Measured boundary and decision

In TestReviewedImport all three rows were permitted. One was excluded, one
was a duplicate, one draft was produced and one case was confirmed. The
source grant covers only the approved follow-up IDs and their revisions
for this project, report and parent snapshot. Check it again at review.
The in-memory example assumes a trusted local reader, fixed immutable pages
and serialized review. It does not provide a transactional authorization
service or retrieve live data. The independent payroll check stands in for
a human decision. The report supplies a selection signal only.

TestCompareDatasetBoundary reports pass for the two parent runs and
invalid_comparison across snapshots. Preserve the prior run and check
Verdict even when Compare returns a nil error.

TestRerunExpandedCorpus measures two calls per side on the expanded dataset.
Coverage is 2/2 and accuracy improves by 0.5 in this fixture.

Kosmify's PatientLeadDataset at f876251a validates an embedded synthetic
document against a schema, rejects duplicate case IDs and already supplies
approved constraints on delivery and lead counts. It has no equivalent
follow-up paging, observation deduplication or label review step. The shared
operation is already DatasetDraft.Seal. There is no demonstrated reduction
on two corpora from adding another constructor. Keep this host example.
Reconsider continuous import with an authorized real source, recurring
volume and a measured cost for repeated manual collection.

### External contracts

[Harbor task configuration](https://docs.harborframework.com/tasks/configuration)
has a versioned task.toml format (the reviewed example uses schema_version
1.4). The [Langfuse Harbor integration](https://langfuse.com/integrations/other/harbor)
exports jobs, trials and rewards. Neither documents a stable mapping to this
host's permitted SavedView, adjudication or dataset lineage. Pin a concrete
schema and verify that mapping before adding an adapter. No dependency on
a planned release is required.

[Session scores](https://langfuse.com/docs/evaluation/evaluation-methods/scores-via-sdk)
can be attached to a session. [Whole-conversation evaluation](https://langfuse.com/resources/engineering/evaluating-sessions-conversations)
also requires a completion boundary and permitted context. A search of evaly
issues and local consumer evidence found no request defining that boundary,
a session rubric or a recurring Harbor import. Revisit with a concrete
consumer and a testable outcome. This example imports neither SDK.
