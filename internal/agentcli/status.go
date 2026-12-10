package agentcli

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/P0me1oo/YZ-Agent/internal/config"
	"github.com/P0me1oo/YZ-Agent/internal/privacy"
)

type instanceRow struct {
	ID      string `json:"id"`
	Mode    string `json:"mode"`
	Panel   string `json:"panel"`
	Target  string `json:"target"`
	Service string `json:"service"`
	Health  string `json:"health"`
}

type instanceSummary struct {
	ID        string `json:"id"`
	PanelURL  string `json:"panel_url,omitempty"`
	Mode      string `json:"mode"`
	MachineID *int   `json:"machine_id"`
}

type installMeta struct {
	ConfigMode       string            `json:"config_mode"`
	Version          string            `json:"version"`
	LatestInstanceID string            `json:"latest_instance_id"`
	InstanceCount    int               `json:"instance_count"`
	HealthPort       int               `json:"health_port"`
	Instances        []instanceSummary `json:"instances"`
	UpdatedAt        string            `json:"updated_at"`
}

func loadInstallMeta(path string) (*installMeta, error) {
	data, err := privacy.ReadFile(path)
	if err != nil {
		if _, loadErr := config.LoadWritableRoot(filepath.Join(filepath.Dir(path), "config.yml")); loadErr == nil {
			data, err = privacy.ReadFile(path)
		}
	}
	if err != nil {
		return nil, err
	}
	meta := &installMeta{}
	if err := json.Unmarshal(data, meta); err != nil {
		return nil, fmt.Errorf("parse install meta: %w", err)
	}
	return meta, nil
}

func writeInstallMeta(path string, root *config.RootConfig) error {
	ver := "unknown"
	if meta, err := loadInstallMeta(path); err == nil && strings.TrimSpace(meta.Version) != "" {
		ver = meta.Version
	}
	return writeInstallMetaVersioned(path, root, ver, "")
}

func writeInstallMetaVersioned(path string, root *config.RootConfig, ver, latestID string) error {
	if ver == "" {
		ver = "unknown"
	}
	instances := normalizeRootInstances(root)
	items := make([]instanceSummary, 0, len(instances))
	for _, inst := range instances {
		id, err := inst.AutoInstanceID()
		if err != nil {
			return err
		}
		if latestID == "" {
			latestID = id
		}
		items = append(items, instanceSummary{
			ID:        id,
			Mode:      instanceMode(inst),
			MachineID: machineIDPtr(&inst),
		})
	}
	meta := installMeta{
		ConfigMode:       "instances",
		Version:          ver,
		LatestInstanceID: latestID,
		InstanceCount:    len(items),
		HealthPort:       root.EffectiveHealthPort(),
		Instances:        items,
		UpdatedAt:        time.Now().UTC().Format("2006-01-02T15:04:05Z"),
	}
	data, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal install meta: %w", err)
	}
	data = append(data, '\n')
	return writePrivateFile(path, data)
}

func runStatus() error {
	fmt.Println("yz-agent status")
	fmt.Println()

	ver := "unknown"
	if meta, err := loadInstallMeta(defaultMetaPath); err == nil {
		ver = meta.Version
	}
	fmt.Printf("  version:  %s\n", ver)
	if paths, err := loadInstallPaths(defaultBinDirFile); err == nil {
		fmt.Printf("  bin-dir:  %s\n", paths.binDir)
	}

	svc := serviceState()
	fmt.Printf("  service:  %s\n", svc)

	health := installedHealth().overall
	fmt.Printf("  health:   %s\n", health)
	fmt.Println()

	rows, err := collectInstanceRows()
	if err != nil {
		fmt.Printf("  (no instances found: %v)\n", err)
		return nil
	}
	return printRows(rows, "text")
}

func runList(args []string) error {
	output := parseOutput(args)
	rows, err := collectInstanceRows()
	if err != nil {
		return err
	}
	return printRows(rows, output)
}

func runInstance(args []string) error {
	if len(args) == 0 {
		return runList(nil)
	}
	if args[0] == "list" {
		return runList(args[1:])
	}
	if args[0] != "get" {
		return fmt.Errorf("unknown instance command: %s", args[0])
	}
	if len(args) < 2 {
		return errors.New("usage: yz-agent instance get <id> [--output text|json]")
	}
	id := args[1]
	output := parseOutput(args[2:])
	rows, err := collectInstanceRows()
	if err != nil {
		return err
	}
	for _, row := range rows {
		if row.ID == id {
			return printRows([]instanceRow{row}, output)
		}
	}
	return fmt.Errorf("instance not found: %s", id)
}

func runHealth() error {
	h := installedHealth().overall
	fmt.Println(h)
	if h == "down" {
		return errors.New("health check failed")
	}
	return nil
}

func instanceMode(inst config.Config) string {
	if inst.IsStandalone() {
		return "standalone"
	}
	return "machine"
}

func collectInstanceRows() ([]instanceRow, error) {
	rows, err := collectRowsFromMeta()
	if err == nil && len(rows) > 0 {
		return rows, nil
	}
	return collectRowsFromConfig()
}

func collectRowsFromMeta() ([]instanceRow, error) {
	meta, err := loadInstallMeta(defaultMetaPath)
	if err != nil {
		return nil, err
	}
	serviceStatus := serviceState()
	health := installedHealth()
	rows := make([]instanceRow, 0, len(meta.Instances))
	for _, inst := range meta.Instances {
		rows = append(rows, instanceRow{
			ID:      inst.ID,
			Mode:    inst.Mode,
			Panel:   inst.PanelURL,
			Target:  formatTarget(inst.Mode, inst.MachineID),
			Service: serviceStatus,
			Health:  health.forBinding(inst.ID, inst.Mode),
		})
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].ID < rows[j].ID })
	return rows, nil
}

func collectRowsFromConfig() ([]instanceRow, error) {
	root, err := config.LoadBindingEnvelopes(defaultConfigPath)
	if err != nil {
		return nil, err
	}
	instances, err := root.NormalizeInstances()
	if err != nil {
		return nil, err
	}
	serviceStatus := serviceState()
	health := localHealth(root.EffectiveHealthPort())
	rows := make([]instanceRow, 0, len(instances))
	for _, inst := range instances {
		mode := instanceMode(*inst)
		rows = append(rows, instanceRow{
			ID:      inst.InstanceID,
			Mode:    mode,
			Panel:   inst.Panel.URL,
			Target:  formatTarget(mode, machineIDPtr(inst)),
			Service: serviceStatus,
			Health:  health.forBinding(inst.InstanceID, mode),
		})
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].ID < rows[j].ID })
	return rows, nil
}

func printRows(rows []instanceRow, output string) error {
	if output == "json" {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(rows)
	}
	var buf bytes.Buffer
	tw := tabwriter.NewWriter(&buf, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\tMODE\tPANEL\tTARGET\tSERVICE\tHEALTH")
	for _, row := range rows {
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n", row.ID, row.Mode, row.Panel, row.Target, row.Service, row.Health)
	}
	tw.Flush()
	_, err := fmt.Print(buf.String())
	return err
}

// BindingHealthKey allows local clients to match a binding without publishing
// panel hostnames or machine numbers on the loopback health endpoint.
func BindingHealthKey(id string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(id)))
}

type BindingHealth struct {
	Status    string `json:"status"`
	Heartbeat bool   `json:"heartbeat"`
}

type localHealthResult struct {
	overall  string
	Bindings map[string]BindingHealth `json:"bindings"`
}

func (h localHealthResult) forBinding(id, mode string) string {
	b, ok := h.Bindings[BindingHealthKey(id)]
	if !ok {
		if h.Bindings != nil {
			return "unknown"
		}
		return h.overall
	}
	if b.Status == "running" && mode == "machine" && !b.Heartbeat {
		return "waiting-heartbeat"
	}
	return b.Status
}

func installedHealth() localHealthResult {
	if root, err := config.LoadBindingEnvelopes(defaultConfigPath); err == nil {
		return localHealth(root.EffectiveHealthPort())
	}
	if meta, err := loadInstallMeta(defaultMetaPath); err == nil {
		return localHealth(meta.HealthPort)
	}
	return localHealth(0)
}

func localHealth(port int) localHealthResult {
	if port == 0 {
		return localHealthResult{overall: "disabled"}
	}
	url := fmt.Sprintf("http://127.0.0.1:%d/healthz", port)
	client := &http.Client{
		Timeout:   3 * time.Second,
		Transport: &http.Transport{Proxy: nil},
	}
	resp, err := client.Get(url)
	if err != nil {
		return localHealthResult{overall: "down"}
	}
	defer resp.Body.Close()
	defer client.CloseIdleConnections()
	h := localHealthResult{overall: "down"}
	_ = json.NewDecoder(resp.Body).Decode(&h)
	if resp.StatusCode == http.StatusOK {
		h.overall = "ok"
	}
	return h
}

func formatTarget(mode string, machineID *int) string {
	if machineID != nil && *machineID > 0 {
		return fmt.Sprintf("machine_id=%d", *machineID)
	}
	if mode == "standalone" {
		return "local"
	}
	return ""
}

func latestInstanceID(instances []*config.Config) string {
	if len(instances) > 0 {
		id, _ := instances[len(instances)-1].AutoInstanceID()
		return id
	}
	return ""
}

func machineIDPtr(cfg *config.Config) *int {
	if cfg.Machine == nil || cfg.Machine.MachineID <= 0 {
		return nil
	}
	vv := cfg.Machine.MachineID
	return &vv
}

func parseOutput(args []string) string {
	for i := 0; i < len(args); i++ {
		if args[i] == "--output" && i+1 < len(args) {
			return args[i+1]
		}
		if strings.HasPrefix(args[i], "--output=") {
			return strings.TrimPrefix(args[i], "--output=")
		}
	}
	return "text"
}
