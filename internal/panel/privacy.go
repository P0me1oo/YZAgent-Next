package panel

import (
	"github.com/P0me1oo/YZ-Agent/internal/nlog"
	"github.com/P0me1oo/YZ-Agent/internal/privacy"
)

func (c *Client) applyPrivacy(policy *privacy.Policy) {
	if policy == nil || policy.Version != 1 || policy.Revision < 1 {
		return
	}
	b := privacy.Bootstrap{URL: c.baseURL, MachineID: c.machineID, NodeID: 0, Token: c.token, HTTPConfirmedURL: c.httpConfirmedURL}
	known := privacy.CurrentPolicy(b, "")
	if policy.Revision < known.Revision {
		return
	}
	if policy.Enabled {
		nlog.ApplyLogPolicy(nlog.LogPolicyKey(c.baseURL, c.machineID, c.nodeID), true)
	} else if applied, ok := privacy.AppliedPolicy(b); ok && applied == *policy {
		nlog.ApplyLogPolicy(nlog.LogPolicyKey(c.baseURL, c.machineID, c.nodeID), false)
	}
	privacy.NotifyPolicy(b, *policy)
}
