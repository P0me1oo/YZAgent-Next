package buildinfo

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xtls/xray-core/core"
	"golang.org/x/mod/modfile"
)

func TestReleaseMetadataMatchesGoModAndEmbeddedCores(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "go.mod"))
	if err != nil {
		t.Fatalf("read go.mod: %v", err)
	}
	parsed, err := modfile.Parse("go.mod", raw, nil)
	if err != nil {
		t.Fatalf("parse go.mod: %v", err)
	}

	requires := make(map[string]string, len(parsed.Require))
	for _, req := range parsed.Require {
		requires[req.Mod.Path] = req.Mod.Version
	}
	replaces := make(map[string]modfile.Replace, len(parsed.Replace))
	for _, rep := range parsed.Replace {
		if strings.HasPrefix(rep.New.Path, ".") || strings.HasPrefix(rep.New.Path, "/") || rep.New.Version == "" {
			t.Fatalf("go.mod contains unpinned or local replace %s => %s %s", rep.Old.Path, rep.New.Path, rep.New.Version)
		}
		replaces[rep.Old.Path] = *rep
	}

	if got := "v" + core.Version(); got != XrayUpstreamTag {
		t.Fatalf("实际 Xray 核心版本 %q 与发布记录 %q 不一致", got, XrayUpstreamTag)
	}
	if core.YZForkVersion != XrayForkVersion {
		t.Fatalf("实际 YZ Xray 版本 %q 与发布记录 %q 不一致", core.YZForkVersion, XrayForkVersion)
	}
	xrayRep, ok := replaces["github.com/xtls/xray-core"]
	if !ok || xrayRep.New.Path != "github.com/P0me1oo/YZ-Xray-core" {
		t.Fatalf("xray-core replace 未指向固定 fork: %+v", xrayRep)
	}
	if len(XrayForkCommit) != 40 || !strings.HasSuffix(xrayRep.New.Version, "-"+XrayForkCommit[:12]) {
		t.Fatalf("go.mod xray-core replace 版本 %q 与 XrayForkCommit %q 不一致", xrayRep.New.Version, XrayForkCommit)
	}

	if got := requires["github.com/sagernet/sing-box"]; got != SingBoxRequestedVersion {
		t.Fatalf("go.mod sing-box require 版本 %q 与 SingBoxRequestedVersion %q 不一致", got, SingBoxRequestedVersion)
	}
	sbRep, ok := replaces["github.com/sagernet/sing-box"]
	if !ok || sbRep.New.Path != "github.com/P0me1oo/YZ-sing-box" {
		t.Fatalf("sing-box replace 未指向固定 fork: %+v", sbRep)
	}
	if sbRep.New.Version != SingBoxResolvedVersion {
		t.Fatalf("go.mod sing-box replace 版本 %q 与 SingBoxResolvedVersion %q 不一致", sbRep.New.Version, SingBoxResolvedVersion)
	}

	if got := requires["github.com/sagernet/sing-anytls"]; got == "" {
		t.Fatal("go.mod 未固定 github.com/sagernet/sing-anytls 依赖版本")
	}
}

func TestReportContainsForkAndDependencyIdentity(t *testing.T) {
	report := Report("yz-agent", "v5.1.2", "2026-07-25T00:00:00Z", "abc1234")
	for _, want := range []string{
		"yz-agent v5.1.2",
		XrayForkVersion,
		XrayUpstreamTag,
		XrayUpstreamCommit,
		XrayForkCommit,
		SingBoxRequestedVersion,
		SingBoxResolvedVersion,
		SingBoxUpstreamCommit,
		SingBoxForkCommit,
		"sing-anytls: module ",
	} {
		if !strings.Contains(report, want) {
			t.Fatalf("report %q does not contain %q", report, want)
		}
	}
	if strings.Contains(report, "compatibility source") {
		t.Fatalf("report still contains obsolete compat wording: %q", report)
	}
}
