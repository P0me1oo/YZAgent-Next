package service

import (
	"context"
	"fmt"
	"path/filepath"
	"time"

	"github.com/P0me1oo/YZ-Agent/internal/model"
	"github.com/P0me1oo/YZ-Agent/internal/nlog"
	"github.com/P0me1oo/YZ-Agent/internal/sourcepolicy"
)

type sourcePolicyStore interface {
	Get(context.Context) (sourcepolicy.Snapshot, error)
}

type sourcePolicyResult struct {
	snapshot sourcepolicy.Snapshot
	err      error
}

// 所有状态只在 Service 主循环内修改，后台仅向结果通道发送不可变快照。
type sourcePolicyState struct {
	store       sourcePolicyStore
	snapshot    sourcepolicy.Snapshot
	results     chan sourcePolicyResult
	active      bool
	lastCheck   time.Time
	dataFailed  bool
	failureHash string
	lastError   string
}

func (s *Service) policyStore() sourcePolicyStore {
	if s.firewall.sourcePolicy.store == nil {
		dir := s.cfg.Kernel.GeoDataDir
		if dir == "" {
			dir = filepath.Join(s.cfg.Kernel.ConfigDir, "geodata")
		}
		s.firewall.sourcePolicy.store = sourcepolicy.ForDir(dir)
	}
	return s.firewall.sourcePolicy.store
}

func (s *Service) prepareSourcePolicy(ctx context.Context, nc *model.NodeSpec) (*model.NodeSpec, error) {
	sp := &s.firewall.sourcePolicy
	if nc == nil || !nc.SourcePolicy.Enabled() {
		sp.dataFailed = false
		sp.failureHash = ""
		sp.lastError = ""
		return nc, nil
	}
	if nc.SourcePolicy.NeedsCN() && !sp.snapshot.Ready() {
		snapshot, err := s.policyStore().Get(ctx)
		if !snapshot.Ready() {
			sp.dataFailed = true
			if err == nil {
				err = fmt.Errorf("大陆来源网段库尚未就绪")
			}
			return nil, err
		}
		if err != nil {
			sp.lastError = err.Error()
			nlog.Core().Warn("使用上一份大陆来源网段库", "error", err)
		}
		sp.snapshot = snapshot
	}
	blocked, err := nc.SourcePolicy.Blocked(sp.snapshot)
	if err != nil {
		return nil, err
	}
	prepared := *nc
	prepared.SourceBlockCIDRs = blocked
	prepared.SourcePolicyReady = true
	sp.dataFailed = false
	return &prepared, nil
}

func (s *Service) refreshSourcePolicyAsync(ctx context.Context) {
	sp := &s.firewall.sourcePolicy
	if s.runtime.lastConfig == nil || !s.runtime.lastConfig.SourcePolicy.NeedsCN() || sp.active || time.Since(sp.lastCheck) < time.Minute {
		return
	}
	if sp.results == nil {
		sp.results = make(chan sourcePolicyResult, 1)
	}
	sp.active = true
	sp.lastCheck = time.Now()
	store, results := s.policyStore(), sp.results
	go func() {
		snapshot, err := store.Get(ctx)
		select {
		case results <- sourcePolicyResult{snapshot, err}:
		case <-ctx.Done():
		}
	}()
}

func (s *Service) applySourcePolicyRefresh(ctx context.Context, result sourcePolicyResult) {
	sp := &s.firewall.sourcePolicy
	sp.active = false
	if s.runtime.lastConfig == nil || !s.runtime.lastConfig.SourcePolicy.NeedsCN() {
		return
	}
	if result.err != nil {
		if result.err.Error() != sp.lastError {
			nlog.Core().Warn("大陆来源网段库更新未完成，保留现有拦截", "error", result.err)
			sp.lastError = result.err.Error()
		}
	} else {
		sp.lastError = ""
	}
	if !result.snapshot.Ready() {
		return
	}
	if result.snapshot.Revision == sp.snapshot.Revision && !sp.dataFailed {
		return
	}
	sp.snapshot = result.snapshot
	// 只恢复因首次网段下载失败而停下的节点，不绕过其他配置错误的保护。
	if sp.dataFailed {
		if s.runtime.failedHash == sp.failureHash {
			s.runtime.failedHash = ""
		}
		sp.dataFailed = false
		sp.failureHash = ""
	}
	s.applyChanges(ctx, true, false)
}
