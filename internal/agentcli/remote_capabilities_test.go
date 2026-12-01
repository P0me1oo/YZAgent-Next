package agentcli

import (
	"errors"
	"testing"
)

func TestRemoteCapabilitiesDescribeActualInstallation(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*remoteChecks)
		reason string
	}{
		{"platform", func(c *remoteChecks) { c.platform = "windows" }, "unsupported_os"},
		{"user", func(c *remoteChecks) { c.uid = 999 }, "root_required"},
		{"manager", func(c *remoteChecks) { c.service = func() (serviceManager, error) { return "", errors.New("missing") } }, "service_manager_missing"},
		{"custom service", func(c *remoteChecks) { c.owned = func(serviceManager) bool { return false } }, "service_unrecognized"},
		{"executor", func(c *remoteChecks) { c.executor = func(serviceManager) bool { return false } }, "executor_missing"},
		{"wrong binary", func(c *remoteChecks) { c.installation = func() bool { return false } }, "installation_invalid"},
		{"complete", func(*remoteChecks) {}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checks := validRemoteChecks()
			tc.change(&checks)
			result := inspectRemote(checks)
			if result.Version != 1 || result.Restart.Reason != tc.reason || result.Upgrade.Reason != tc.reason ||
				result.Restart.Supported != (tc.reason == "") || result.Upgrade.Supported != (tc.reason == "") {
				t.Fatalf("incorrect capabilities: %+v", result)
			}
		})
	}
	checks := validRemoteChecks()
	checks.upgrade = func(serviceManager) bool { return false }
	result := inspectRemote(checks)
	if !result.Restart.Supported || result.Upgrade.Supported || result.Upgrade.Reason != "installation_invalid" {
		t.Fatal("independent restart capability lost", result)
	}
}

func validRemoteChecks() remoteChecks {
	return remoteChecks{
		platform: "linux", uid: 0,
		service:      func() (serviceManager, error) { return serviceManagerSystemd, nil },
		executor:     func(serviceManager) bool { return true },
		owned:        func(serviceManager) bool { return true },
		installation: func() bool { return true },
		upgrade:      func(serviceManager) bool { return true },
	}
}
