package model

type CustomRouteRule struct {
	Name     string      `json:"name,omitempty" yaml:"name,omitempty"`
	Disabled bool        `json:"disabled,omitempty" yaml:"disabled,omitempty"`
	Match    RouteMatch  `json:"match,omitempty" yaml:"match,omitempty"`
	Action   RouteAction `json:"action" yaml:"action,omitempty"`
}

type RouteMatch struct {
	Domains        []string `json:"domains,omitempty" yaml:"domains,omitempty"`
	DomainSuffixes []string `json:"domain_suffixes,omitempty" yaml:"domain_suffixes,omitempty"`
	IPCIDRs        []string `json:"ip_cidrs,omitempty" yaml:"ip_cidrs,omitempty"`
	Ports          []string `json:"ports,omitempty" yaml:"ports,omitempty"`
	Networks       []string `json:"networks,omitempty" yaml:"networks,omitempty"`
	SourceCIDRs    []string `json:"source_cidrs,omitempty" yaml:"source_cidrs,omitempty"`
	SourcePorts    []string `json:"source_ports,omitempty" yaml:"source_ports,omitempty"`
}

type RouteAction struct {
	Type   string `json:"type" yaml:"type,omitempty"`
	Target string `json:"target,omitempty" yaml:"target,omitempty"`
}
