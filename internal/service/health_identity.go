package service

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"slices"
	"time"

	"github.com/P0me1oo/YZ-Agent/internal/model"
)

func independentProbe(node *model.NodeSpec) bool {
	return node.HealthProbeIdentity() != nil
}

// Source grants contain exact local interface addresses and, for a forwarding
// round, the configured forwarding endpoint. They never allow arbitrary clients.
func healthProbeSources(ctx context.Context, forwarding string) ([]string, error) {
	addresses, err := net.InterfaceAddrs()
	if err != nil {
		return nil, err
	}
	sources := []string{"127.0.0.1", "::1"}
	for _, address := range addresses {
		prefix, err := netip.ParsePrefix(address.String())
		if err != nil || prefix.Addr().IsUnspecified() || prefix.Addr().IsMulticast() {
			continue
		}
		sources = append(sources, prefix.Addr().Unmap().String())
	}
	if forwarding != "" {
		lookup, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		ips, err := net.DefaultResolver.LookupNetIP(lookup, "ip", forwarding)
		// A broken forwarding endpoint must not suppress the local/relay
		// checks. Its own protocol request reports the DNS or source failure.
		if err != nil {
			slices.Sort(sources)
			return slices.Compact(sources), nil
		}
		for _, ip := range ips {
			if ip.IsValid() && !ip.IsUnspecified() && !ip.IsMulticast() {
				sources = append(sources, ip.Unmap().String())
			}
		}
	}
	slices.Sort(sources)
	return slices.Compact(sources), nil
}

func (s *Service) beginHealthProbe(
	ctx context.Context, destinations []string, forwarding string,
) (func(), error) {
	probe, ok := s.kernel.(interface {
		BeginHealthProbe(context.Context, []string, []string) (func(), error)
	})
	if !ok {
		return nil, errors.New("核心不支持独立探测身份")
	}
	sources, err := healthProbeSources(ctx, forwarding)
	if err != nil {
		return nil, err
	}
	return probe.BeginHealthProbe(ctx, destinations, sources)
}
