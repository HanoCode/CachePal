// Package fda detects macOS Full Disk Access authorization (design-baseline §5.2).
//
// IMPORTANT: fileExists / isReadableFile are NOT valid detectors — TCC returns
// a short-circuit before the read. We must actually READ a protected file and
// let the failure register. Platform-specific implementations live behind
// build tags so non-darwin platforms are unaffected.
package fda

// Status is the coarse authorization level used by the UI to fold/unfold
// categories. It is intentionally not a precise permission inventory.
type Status int

const (
	StatusUnknown Status = iota // no detection possible (non-darwin)
	StatusFull                  // full disk access granted
	StatusPartial               // some folders granted (best-effort)
	StatusDenied                // full disk access refused
)

// Detection is the result of a real read attempt.
type Detection struct {
	Status  Status `json:"status"`
	Granted bool   `json:"granted"`
	Detail  string `json:"detail"`
}

// Category describes whether a scan category needs FDA and whether it is
// currently usable.
type Category struct {
	ID        string `json:"id"`
	NeedsFDA  bool   `json:"needsFDA"`
	Available bool   `json:"available"`
	Reason    string `json:"reason"`
}
