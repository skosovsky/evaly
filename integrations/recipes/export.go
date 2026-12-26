package recipes

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"reflect"
	"sync"
	"unicode/utf8"

	"github.com/skosovsky/metry"
	"github.com/skosovsky/metry/genai"

	"github.com/skosovsky/evaly"
)

const exportRevision = "export"

// EvaluationRecord retains metric semantics the telemetry DTO cannot represent.
// Artifact remains authoritative; this sidecar must be retained by the host.
type EvaluationRecord struct {
	Evaluation  genai.Evaluation  `json:"Evaluation"`
	Kind        string            `json:"Kind"`
	GradeStatus evaly.GradeStatus `json:"GradeStatus"`
	Metric      *evaly.Metric     `json:"Metric"`
}

func identity(value any) string {
	data, err := json.Marshal(value)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// ProjectEvaluations requires a frozen experiment and explicit export policy identity.
func ProjectEvaluations(e evaly.Experiment, policy string) ([]EvaluationRecord, error) {
	if !validID(policy) {
		return nil, evaly.ErrInvalid
	}
	record := e.Record()
	if _, err := evaly.RestoreExperiment(record); err != nil {
		return nil, err
	}
	records := make([]EvaluationRecord, 0)

	for _, trial := range record.Trials {
		for _, g := range trial.Grades {
			for _, a := range g.Assertions {
				outcome := "fail"
				if a.Pass {
					outcome = "pass"
				}
				records = append(
					records,
					evaluationResult(record.Manifest, policy, trial, g, "assertion", a.Name, nil, outcome, nil),
				)
			}
			for _, m := range g.Metrics {
				value := m.Value
				records = append(
					records,
					evaluationResult(record.Manifest, policy, trial, g, "metric", m.Name, &value, "", &m),
				)
			}
			if g.Status != evaly.Scored {
				records = append(
					records,
					evaluationResult(record.Manifest, policy, trial, g, "status", "measurement", nil, "", nil),
				)
			}
		}
		for _, g := range trial.SkippedGraders {
			records = append(records, evaluationResult(
				record.Manifest,
				policy,
				trial,
				evaly.Grade{
					Revision:     g.Revision,
					Status:       evaly.InsufficientEvidence,
					Dispatched:   false,
					Metrics:      nil,
					Assertions:   nil,
					Reasons:      nil,
					EvidenceRefs: nil,
					Usage:        evaly.Usage{Known: false, Units: 0},
				},
				"status",
				"measurement",
				nil,
				"",
				nil,
			))
		}
	}
	return records, nil
}

func evaluationResult(
	manifest evaly.ExperimentManifest,
	policy string,
	trial evaly.TrialRecord,
	g evaly.Grade,
	kind, name string,
	score *float64,
	outcome string,
	metric *evaly.Metric,
) EvaluationRecord {
	status := genai.EvaluationSkipped
	switch g.Status {
	case evaly.Scored:
		status = genai.EvaluationSucceeded
	case evaly.GraderError:
		status = genai.EvaluationFailed
	case evaly.NotApplicable, evaly.InsufficientEvidence:
		status = genai.EvaluationSkipped
	}
	return EvaluationRecord{
		Kind: kind, GradeStatus: g.Status, Metric: metric,
		Evaluation: genai.Evaluation{
			ObservationID: identity(
				[]any{manifest.ID, manifest.Revision, trial.ID, g.Revision, kind, name, policy},
			),
			Metric:  genai.EvaluationMetric(name),
			Status:  status,
			Score:   score,
			Outcome: outcome,
			Association: genai.EvaluationAssociation{
				ExperimentID:     manifest.ID,
				DatasetReference: manifest.Dataset,
				CaseID:           trial.CaseID,
				TrialID:          trial.ID,
			},
			Provenance: genai.EvaluationProvenance{
				TargetReference: manifest.Provenance.Target,
				GraderReference: identity(g.Revision),
			},
			ArtifactReference: manifest.Revision,
			Reasoning:         "", TraceReference: nil,
		},
	}
}

// OperationKey names one trusted host operation in a sealed experiment.
type OperationKey struct {
	Scope, ExperimentID, Revision, TrialID string
}

// OperationLink is returned only by a trusted host journal.
type OperationLink struct {
	Key    OperationKey
	Permit bool
	Handle metry.AsyncHandle
}

// Correlation is optional. Scope comes from authenticated host routing.
// Lookup returns nil for an absent operation and must not perform delivery.
type Correlation struct {
	Scope  string
	Lookup func(context.Context, OperationKey) (*OperationLink, error)
}

func (c Correlation) bind(ctx context.Context, rows []EvaluationRecord) error {
	handles := make(map[string]*metry.AsyncHandle)
	for i := range rows {
		if err := ctx.Err(); err != nil {
			return err
		}
		v := &rows[i].Evaluation
		a := v.Association
		if _, ok := handles[a.TrialID]; !ok {
			key := OperationKey{
				Scope:        c.Scope,
				ExperimentID: a.ExperimentID,
				Revision:     v.ArtifactReference,
				TrialID:      a.TrialID,
			}
			handle, err := c.resolve(ctx, key)
			if err != nil {
				return err
			}
			handles[a.TrialID] = handle
		}
		v.TraceReference = handles[a.TrialID]
	}
	return nil
}

// EvaluationSink requires both a privacy projection and a host atomic delivery
// callback. DeliverOne owns persistence/dedup and must honor ctx.
type EvaluationSink struct {
	Correlation *Correlation
	Policy      string
	Project     func(context.Context, EvaluationRecord) (EvaluationRecord, error)
	DeliverOne  func(context.Context, EvaluationRecord) error
	// BindDelivery atomically reserves the batch and all child digests before sending.
	// Configure only together with an idempotent DeliverOne.
	BindDelivery func(ctx context.Context, id, digest string, children map[string]string) error
}

func (s EvaluationSink) Validate() error {
	if s.Correlation != nil && (!validID(s.Correlation.Scope) || s.Correlation.Lookup == nil) {
		return evaly.ErrInvalid
	}
	if !validID(s.Policy) || s.Project == nil || s.DeliverOne == nil {
		return evaly.ErrInvalid
	}
	return nil
}
func (s EvaluationSink) Capabilities() evaly.ExportCapabilities {
	return evaly.ExportCapabilities{Deduplication: s.BindDelivery != nil, EnvelopeVersion: 1, BooleanOnly: false}
}
func (s EvaluationSink) Deliver(ctx context.Context, d evaly.DeliveryRecord) error {
	if err := s.Validate(); err != nil {
		return err
	}
	if !validID(d.ObservationID) {
		return evaly.ErrInvalid
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := evaly.ValidateEnvelope(d.Artifact); err != nil {
		return err
	}
	if d.Artifact.Kind != "experiment" {
		return evaly.ErrUnsupported
	}
	record, err := evaly.DecodeWire[evaly.ExperimentRecord](d.Artifact.Data)
	if err != nil {
		return evaly.ErrInvalid
	}
	if d.Artifact.ID != record.Manifest.ID {
		return evaly.ErrConflict
	}
	experiment, err := evaly.RestoreExperiment(record)
	if err != nil {
		return err
	}
	results, err := ProjectEvaluations(experiment, s.Policy)
	if err != nil {
		return err
	}
	if s.Correlation != nil {
		if err = s.Correlation.bind(ctx, results); err != nil {
			return err
		}
	}
	for i, original := range results {
		if err = ctx.Err(); err != nil {
			return err
		}
		projected, projectErr := s.projectRecord(ctx, original)
		if projectErr != nil {
			return projectErr
		}
		results[i] = projected
	}
	return s.send(ctx, d, results)
}

func (s EvaluationSink) send(ctx context.Context, d evaly.DeliveryRecord, results []EvaluationRecord) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if s.BindDelivery != nil {
		parts := []string{d.Artifact.Checksum, s.Policy}
		children := make(map[string]string, len(results))
		for _, r := range results {
			digest := r.digest()
			if digest == "" {
				return evaly.ErrInvalid
			}
			key := r.Evaluation.ObservationID
			if _, exists := children[key]; exists {
				return evaly.ErrConflict
			}
			children[key] = digest
			parts = append(parts, digest)
		}
		if err := s.BindDelivery(ctx, d.ObservationID, identity(parts), children); err != nil {
			return err
		}
	}
	for _, r := range results {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := s.DeliverOne(ctx, r); err != nil {
			return err
		}
	}
	return nil
}

func (s EvaluationSink) projectRecord(ctx context.Context, original EvaluationRecord) (EvaluationRecord, error) {
	detached := original.clone()
	projected, projectErr := s.Project(ctx, detached)
	if projectErr != nil {
		return EvaluationRecord{}, projectErr
	}
	if !sameMeasurement(original, projected) {
		return EvaluationRecord{}, evaly.ErrConflict
	}
	if err := validateRecord(projected); err != nil {
		return EvaluationRecord{}, evaly.ErrInvalid
	}
	return projected.clone(), nil
}

// Keep the opaque SDK handle intact. JSON cannot copy its private state.
func (r EvaluationRecord) clone() EvaluationRecord {
	if r.Metric != nil {
		m := *r.Metric
		r.Metric = &m
	}
	if r.Evaluation.Score != nil {
		v := *r.Evaluation.Score
		r.Evaluation.Score = &v
	}
	if r.Evaluation.TraceReference != nil {
		h := *r.Evaluation.TraceReference
		r.Evaluation.TraceReference = &h
	}
	return r
}

func sameMeasurement(a, b EvaluationRecord) bool {
	return a.Kind == b.Kind && a.GradeStatus == b.GradeStatus && reflect.DeepEqual(a.Metric, b.Metric) &&
		a.Evaluation.ObservationID == b.Evaluation.ObservationID && a.Evaluation.Metric == b.Evaluation.Metric &&
		a.Evaluation.Status == b.Evaluation.Status && reflect.DeepEqual(a.Evaluation.Score, b.Evaluation.Score) && a.Evaluation.Outcome == b.Evaluation.Outcome &&
		redacted(a.Evaluation.Association.ExperimentID, b.Evaluation.Association.ExperimentID) &&
		redacted(a.Evaluation.Association.DatasetReference, b.Evaluation.Association.DatasetReference) &&
		redacted(a.Evaluation.Association.CaseID, b.Evaluation.Association.CaseID) &&
		redacted(a.Evaluation.Association.TrialID, b.Evaluation.Association.TrialID) &&
		redacted(a.Evaluation.Provenance.TargetReference, b.Evaluation.Provenance.TargetReference) &&
		redacted(a.Evaluation.Provenance.GraderReference, b.Evaluation.Provenance.GraderReference) &&
		redacted(a.Evaluation.ArtifactReference, b.Evaluation.ArtifactReference) &&
		b.Evaluation.Reasoning == "" && (b.Evaluation.TraceReference == nil || reflect.DeepEqual(a.Evaluation.TraceReference, b.Evaluation.TraceReference))
}

func redacted(before, after string) bool { return after == "" || before == after }

func validateRecord(r EvaluationRecord) error {
	if err := r.Evaluation.Validate(); err != nil || r.Evaluation.Reasoning != "" {
		return evaly.ErrInvalid
	}
	if r.Metric != nil && (!validID(r.Metric.Unit) || !validID(r.Metric.ScaleRevision)) {
		return evaly.ErrInvalid
	}
	return validateSidecar(r)
}

func validateSidecar(r EvaluationRecord) error {
	switch r.Kind {
	case "metric":
		if r.GradeStatus != evaly.Scored || r.Metric == nil || r.Evaluation.Score == nil ||
			r.Evaluation.Status != genai.EvaluationSucceeded ||
			r.Metric.Value != *r.Evaluation.Score ||
			string(r.Evaluation.Metric) != r.Metric.Name {
			return evaly.ErrInvalid
		}
		return evaly.ValidateGrade(
			evaly.Grade{
				Revision: evaly.GraderRevision{
					ID:             exportRevision,
					Implementation: exportRevision,
					Rubric:         exportRevision,
					Model:          "",
					Prompt:         "",
					Configuration:  "",
				},
				Dispatched:   false,
				Assertions:   nil,
				Reasons:      nil,
				EvidenceRefs: nil,
				Usage:        evaly.Usage{Known: false, Units: 0},
				Status:       evaly.Scored,
				Metrics:      []evaly.Metric{*r.Metric},
			},
		)
	case "assertion":
		if r.GradeStatus != evaly.Scored || r.Metric != nil || r.Evaluation.Score != nil ||
			r.Evaluation.Status != genai.EvaluationSucceeded ||
			(r.Evaluation.Outcome != "pass" && r.Evaluation.Outcome != "fail") {
			return evaly.ErrInvalid
		}
	case "status":
		if r.Metric != nil || r.Evaluation.Score != nil || r.Evaluation.Outcome != "" {
			return evaly.ErrInvalid
		}
		switch r.GradeStatus {
		case evaly.GraderError:
			if r.Evaluation.Status != genai.EvaluationFailed {
				return evaly.ErrInvalid
			}
		case evaly.InsufficientEvidence, evaly.NotApplicable:
			if r.Evaluation.Status != genai.EvaluationSkipped {
				return evaly.ErrInvalid
			}
		case evaly.Scored:
			return evaly.ErrInvalid
		default:
			return evaly.ErrInvalid
		}
	default:
		return evaly.ErrUnsupported
	}
	return nil
}

// LocalRegistry is a process-local host reference. Configure Recorder before use.
// It retains projected content to reject ID reuse; it is not a durable outbox.
type LocalRegistry struct {
	mu       sync.Mutex
	Recorder *genai.EvaluationRecorder
	records  map[string]registration
	batches  map[string]string
}

func (r *LocalRegistry) Deliver(ctx context.Context, e EvaluationRecord) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.Recorder == nil {
		return evaly.ErrInvalid
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := validateRecord(e); err != nil {
		return evaly.ErrInvalid
	}
	key := e.Evaluation.ObservationID
	digest := e.digest()
	if digest == "" {
		return evaly.ErrInvalid
	}
	old := r.records[key]
	if old.digest != "" && old.digest != digest {
		return evaly.ErrConflict
	}
	if old.accepted {
		return nil
	}
	if err := r.Recorder.Record(ctx, e.Evaluation); err != nil {
		return err
	}
	if r.records == nil {
		r.records = make(map[string]registration)
	}
	r.records[key] = registration{digest: digest, accepted: true}
	return nil
}

func (c Correlation) resolve(ctx context.Context, key OperationKey) (*metry.AsyncHandle, error) {
	entry, err := c.Lookup(ctx, key)
	if err != nil || entry == nil {
		return nil, err
	}
	if entry.Key != key {
		return nil, evaly.ErrConflict
	}
	if !entry.Permit {
		return nil, nil //nolint:nilnil // No grant means standalone delivery.
	}
	h := entry.Handle
	if _, err = h.Marshal(); err != nil {
		return nil, evaly.ErrInvalid
	}
	return &h, nil
}

func (r EvaluationRecord) digest() string {
	var token string
	if h := r.Evaluation.TraceReference; h != nil {
		encoded, err := h.Marshal()
		if err != nil {
			return ""
		}
		token = encoded
	}
	return identity([]any{r, token})
}

// BindDelivery pins one immutable batch in this process. An identical retry
// still visits every child so that previously missing records can be sent.
func (r *LocalRegistry) BindDelivery(ctx context.Context, id, digest string, children map[string]string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if !validID(id) || !validID(digest) || r.Recorder == nil {
		return evaly.ErrInvalid
	}
	if old, ok := r.batches[id]; ok && old != digest {
		return evaly.ErrConflict
	}
	for key, value := range children {
		if !validID(key) || !validID(value) {
			return evaly.ErrInvalid
		}
		if old, ok := r.records[key]; ok && old.digest != value {
			return evaly.ErrConflict
		}
	}
	if r.batches == nil {
		r.batches = make(map[string]string)
	}
	if r.records == nil {
		r.records = make(map[string]registration)
	}
	r.batches[id] = digest
	for key, value := range children {
		if _, ok := r.records[key]; !ok {
			r.records[key] = registration{digest: value, accepted: false}
		}
	}
	return nil
}

type registration struct {
	digest   string
	accepted bool
}

func validID(s string) bool { return s != "" && utf8.ValidString(s) }
