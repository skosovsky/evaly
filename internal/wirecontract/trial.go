package wirecontract

import "slices"

func trialCodes() []string {
	return []string{
		"",
		"unspecified",
		"setup_failure",
		"setup_cancelled",
		"unsupported_case_evidence",
		"codec_failure",
		"cancelled_before_prepare",
		"reservation_failure",
		"release_failure",
		"dispatch_claim_failure",
		"cancelled_before_dispatch",
		"target_failure",
		"target_cancelled",
		"critical_evidence_loss",
		"invalid_usage",
		"reconciliation_failure",
		"grading_cancelled",
		"projection_unavailable",
		"grader_budget_exhausted",
		"grader_release_failure",
		"grader_dispatch_claim_failure",
		"grader_reconciliation_failure",
		"cleanup_failure",
		"infrastructure_stop",
	}
}

// TrialCode drops free-form details from execution diagnostics.
func TrialCode(value string) string {
	if slices.Contains(trialCodes(), value) {
		return value
	}
	return "unspecified"
}
