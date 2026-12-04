package privacy

import "sync"

type Policy struct {
	Version  int   `json:"version"`
	Revision int64 `json:"revision"`
	Enabled  bool  `json:"enabled"`
}

type Report struct {
	Revision    int64  `json:"revision"`
	Phase       string `json:"phase"`
	Error       string `json:"error,omitempty"`
	KeyID       string `json:"key_id,omitempty"`
	LogFailures uint64 `json:"log_failures"`
}

var policies sync.Map
var reports sync.Map
var policyWake = make(chan struct{}, 1)

func CurrentPolicy(b Bootstrap, path string) Policy {
	if value, ok := policies.Load(b.authenticationKey(b.Credential(path))); ok {
		return value.(Policy)
	}
	return Policy{}
}

func RecordReport(b Bootstrap, path string, report Report) {
	reports.Store(b.authenticationKey(b.Credential(path)), report)
}

func Wake() <-chan struct{} { return policyWake }

// Notifications only wake the file worker; disabling logs waits for completed restoration.
func NotifyPolicy(b Bootstrap, policy Policy) {
	if policy.Version != 1 || policy.Revision <= 0 {
		return
	}
	current := CurrentPolicy(b, "")
	if current.Revision == policy.Revision {
		return
	}
	select {
	case policyWake <- struct{}{}:
	default:
	}
}

func UpdateLogReport(b Bootstrap, path string, failures uint64, broken bool) {
	key := b.authenticationKey(b.Credential(path))
	value, ok := reports.Load(key)
	if !ok {
		return
	}
	report := value.(Report)
	report.LogFailures = failures
	if broken && report.Phase == "protected" {
		report.Error = "log_write_failed"
	}
	if !broken && report.Error == "log_write_failed" {
		report.Error = ""
	}
	reports.Store(key, report)
}

func NeedsApply(b Bootstrap, path string) bool {
	policy := CurrentPolicy(b, path)
	value, ok := reports.Load(b.authenticationKey(b.Credential(path)))
	if !ok {
		return true
	}
	report := value.(Report)
	return report.Revision != policy.Revision || report.Phase == "applying" || report.Phase == "error"
}

func AppliedPolicy(b Bootstrap) (Policy, bool) {
	value, ok := reports.Load(b.authenticationKey(b.Credential("")))
	if !ok {
		return Policy{}, false
	}
	p := CurrentPolicy(b, "")
	r := value.(Report)
	return p, r.Revision == p.Revision && r.Phase == "disabled" && !p.Enabled
}
