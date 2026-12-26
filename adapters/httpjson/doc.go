// Package httpjson provides a bounded JSON v3 target bridge with caller-owned
// codecs and explicit evidence delivery. Delivered events and known usage
// survive target errors. Transport loss marks evidence incomplete.
//
// For operations with side effects, give [Target] a dedicated [http.Client] whose
// CheckRedirect returns [http.ErrUseLastResponse]. Disable automatic retries in
// transports and wrappers. A single Do call can otherwise replay a POST.
// Reconcile effects in the host journal before issuing another request.
package httpjson
