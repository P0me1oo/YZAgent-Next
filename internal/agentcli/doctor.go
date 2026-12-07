package agentcli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/P0me1oo/YZ-Agent/internal/config"
	"github.com/P0me1oo/YZ-Agent/internal/timesync"
	"gopkg.in/yaml.v3"
)

type timeDoctorResult struct {
	ConfiguredEnabled bool              `json:"configured_enabled"`
	Servers           []string          `json:"servers"`
	Probe             timesync.Snapshot `json:"probe"`
}

func runDoctor(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: yz-agent doctor time [--config PATH] [--output text|json]")
	}
	switch args[0] {
	case "time":
		return runDoctorTime(args[1:])
	default:
		return fmt.Errorf("unknown doctor command: %s", args[0])
	}
}

func runDoctorTime(args []string) error {
	configPath := defaultConfigPath
	output := "text"
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--config":
			if i+1 >= len(args) {
				return errors.New("--config requires a path")
			}
			i++
			configPath = args[i]
		case "--output":
			if i+1 >= len(args) {
				return errors.New("--output requires text or json")
			}
			i++
			output = strings.ToLower(strings.TrimSpace(args[i]))
			if output != "text" && output != "json" {
				return fmt.Errorf("output must be text or json, got %q", output)
			}
		default:
			return fmt.Errorf("unknown doctor time flag: %s", args[i])
		}
	}

	timeConfig, configuredEnabled, err := loadDoctorTimeConfig(configPath)
	if err != nil {
		return err
	}
	// doctor 始终执行只读探测，即使运行时自动校准被显式关闭。
	probeEnabled := true
	timeConfig.Enabled = &probeEnabled
	manager := timesync.New(timeConfig)
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(timeConfig.Timeout+1)*time.Second)
	defer cancel()
	snapshot, probeErr := manager.Check(ctx)
	result := timeDoctorResult{
		ConfiguredEnabled: configuredEnabled,
		Servers:           append([]string(nil), timeConfig.Servers...),
		Probe:             snapshot,
	}
	if err := printTimeDoctor(os.Stdout, output, result); err != nil {
		return err
	}
	if probeErr != nil {
		return fmt.Errorf("time check failed: %w", probeErr)
	}
	if snapshot.Status != timesync.StatusNormal {
		return fmt.Errorf("time check status is %s (offset %d ms)", snapshot.Status, snapshot.OffsetMS)
	}
	return nil
}

func loadDoctorTimeConfig(path string) (config.TimeSyncConfig, bool, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return config.TimeSyncConfig{}, false, fmt.Errorf("read config: %w", err)
	}
	root := &config.RootConfig{}
	if err := yaml.Unmarshal(data, root); err != nil {
		return config.TimeSyncConfig{}, false, fmt.Errorf("parse config: %w", err)
	}
	if len(root.Instances) == 0 {
		resolved := config.ResolveTimeSync(root.Config.TimeSync, config.TimeSyncConfig{})
		if err := config.ValidateTimeSync(resolved); err != nil {
			return config.TimeSyncConfig{}, false, err
		}
		return resolved, resolved.IsEnabled(), nil
	}
	resolved := config.ResolveTimeSync(root.Instances[0].TimeSync, root.Config.TimeSync)
	if err := config.ValidateTimeSync(resolved); err != nil {
		return config.TimeSyncConfig{}, false, err
	}
	for i := 1; i < len(root.Instances); i++ {
		other := config.ResolveTimeSync(root.Instances[i].TimeSync, root.Config.TimeSync)
		if err := config.ValidateTimeSync(other); err != nil {
			return config.TimeSyncConfig{}, false, fmt.Errorf("instances[%d]: %w", i, err)
		}
		if !resolved.Equal(other) {
			return config.TimeSyncConfig{}, false, fmt.Errorf("time_sync differs between instances[0] and instances[%d]", i)
		}
	}
	return resolved, resolved.IsEnabled(), nil
}

func printTimeDoctor(w io.Writer, output string, result timeDoctorResult) error {
	if output == "json" {
		encoder := json.NewEncoder(w)
		encoder.SetIndent("", "  ")
		return encoder.Encode(result)
	}
	configured := "enabled"
	if !result.ConfiguredEnabled {
		configured = "disabled"
	}
	fmt.Fprintln(w, "time sync doctor")
	fmt.Fprintf(w, "  configured: %s\n", configured)
	fmt.Fprintf(w, "  status:     %s\n", result.Probe.Status)
	fmt.Fprintf(w, "  offset:     %d ms\n", result.Probe.OffsetMS)
	if result.Probe.Source != "" {
		fmt.Fprintf(w, "  source:     %s\n", result.Probe.Source)
	}
	if result.Probe.LastSuccess != nil {
		fmt.Fprintf(w, "  checked_at: %s\n", result.Probe.LastSuccess.UTC().Format(time.RFC3339))
	}
	if result.Probe.LastError != "" {
		fmt.Fprintf(w, "  error:      %s\n", result.Probe.LastError)
	}
	fmt.Fprintf(w, "  servers:    %s\n", strings.Join(result.Servers, ", "))
	return nil
}
