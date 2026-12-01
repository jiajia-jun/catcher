package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"catcher/internal/domain/entity"
)

// newRateHarness 返回时钟可控的测试环境，并关闭假刷新延迟
func newRateHarness(t *testing.T) (*harness, *time.Time) {
	t.Helper()
	h := newHarness(t)
	now := time.Date(2026, 10, 22, 12, 0, 0, 0, time.UTC)
	h.svc.now = func() time.Time { return now }
	h.svc.fakeRefreshDelay = 0
	return h, &now
}

// seedRuns 按从旧到新的顺序写入平台的刷新记录
func seedRuns(t *testing.T, runs *fakeRuns, p entity.Platform, started []time.Time) {
	t.Helper()
	for _, at := range started {
		run := &entity.FetchRun{AccountID: 1, Platform: p, StartedAt: at}
		if err := runs.Create(context.Background(), run); err != nil {
			t.Fatal(err)
		}
	}
}

// waitFinishedStatuses 读取 refresh.all-finished 的 statuses
func (h *harness) waitFinishedStatuses(t *testing.T) map[string]string {
	t.Helper()
	deadline := time.After(3 * time.Second)
	for {
		select {
		case name := <-h.events:
			var payload any
			select {
			case payload = <-h.eventBody:
			case <-deadline:
				t.Fatal("等待刷新结束超时")
			}
			if name != "refresh.all-finished" {
				continue
			}
			m, ok := payload.(map[string]any)
			if !ok {
				t.Fatalf("结束事件类型异常: %T", payload)
			}
			statuses, _ := m["statuses"].(map[string]string)
			return statuses
		case <-deadline:
			t.Fatal("等待刷新结束超时")
		}
	}
}

func TestRateLimitBlocksSeventhRefresh(t *testing.T) {
	h, _ := newRateHarness(t)
	platforms := []entity.Platform{entity.PlatformYuketang}

	var last []PlatformResult
	for i := 0; i < refreshRateMax+1; i++ {
		last = h.svc.RefreshSync(context.Background(), platforms)
	}

	if last[0].Status != entity.RunRateLimited {
		t.Fatalf("第 7 次状态 = %s, want rate_limited", last[0].Status)
	}
	if last[0].RetryAfter != refreshRateWindow {
		t.Fatalf("RetryAfter = %s, want %s", last[0].RetryAfter, refreshRateWindow)
	}
	if got := h.fetcher.callCount(); got != refreshRateMax {
		t.Fatalf("抓取调用 = %d, want %d", got, refreshRateMax)
	}
	h.runs.mu.Lock()
	defer h.runs.mu.Unlock()
	if len(h.runs.created) != refreshRateMax {
		t.Fatalf("刷新记录 = %d, want %d（假刷新不写记录）", len(h.runs.created), refreshRateMax)
	}
}

func TestRateLimitAllowsExactlyAtWindowEdge(t *testing.T) {
	h, now := newRateHarness(t)
	started := make([]time.Time, 0, refreshRateMax)
	for i := 0; i < refreshRateMax; i++ {
		// 最早一条恰好 60 秒前，其余更近；窗口边界按放行处理
		started = append(started, now.Add(-refreshRateWindow+time.Duration(i)*time.Second))
	}
	seedRuns(t, h.runs, entity.PlatformYuketang, started)

	results := h.svc.RefreshSync(context.Background(), []entity.Platform{entity.PlatformYuketang})

	if results[0].Status != entity.RunSuccess {
		t.Fatalf("状态 = %s, want success", results[0].Status)
	}
	if h.fetcher.callCount() != 1 {
		t.Fatalf("抓取调用 = %d, want 1", h.fetcher.callCount())
	}
}

func TestRateLimitAllowsFewerThanMax(t *testing.T) {
	h, now := newRateHarness(t)
	started := make([]time.Time, 0, refreshRateMax-1)
	for i := 0; i < refreshRateMax-1; i++ {
		started = append(started, now.Add(-time.Duration(i)*time.Second))
	}
	seedRuns(t, h.runs, entity.PlatformYuketang, started)

	results := h.svc.RefreshSync(context.Background(), []entity.Platform{entity.PlatformYuketang})

	if results[0].Status != entity.RunSuccess {
		t.Fatalf("状态 = %s, want success", results[0].Status)
	}
}

func TestRateLimitQueryErrorAllowsRefresh(t *testing.T) {
	h, _ := newRateHarness(t)
	h.runs.recentErr = errors.New("database is locked")

	results := h.svc.RefreshSync(context.Background(), []entity.Platform{entity.PlatformYuketang})

	if results[0].Status != entity.RunSuccess {
		t.Fatalf("状态 = %s, want success", results[0].Status)
	}
	if h.fetcher.callCount() != 1 {
		t.Fatalf("抓取调用 = %d, want 1", h.fetcher.callCount())
	}
}

// 未登录优先于限流：返回 AUTH_REQUIRED，且不查刷新记录
func TestRateLimitNotCheckedWithoutSession(t *testing.T) {
	h, now := newRateHarness(t)
	started := make([]time.Time, 0, refreshRateMax)
	for i := 0; i < refreshRateMax; i++ {
		started = append(started, now.Add(-time.Duration(i)*time.Second))
	}
	seedRuns(t, h.runs, entity.PlatformYuketang, started)
	h.sessions.secret = nil

	results := h.svc.RefreshSync(context.Background(), []entity.Platform{entity.PlatformYuketang})

	if results[0].Status != entity.RunFailed || results[0].Error == nil ||
		results[0].Error.Code != "AUTH_REQUIRED" {
		t.Fatalf("结果 = %#v", results[0])
	}
	if h.runs.recentCalls != 0 {
		t.Fatalf("未登录时不应查询限额: %d", h.runs.recentCalls)
	}
	if h.fetcher.callCount() != 0 {
		t.Fatal("未登录时不应发起抓取")
	}
}

// 自动续期后的重放属于同一次刷新，不重复计数
func TestRateLimitCountsRenewedRefreshOnce(t *testing.T) {
	h, _ := newRateHarness(t)
	steps := make([]fetchStep, 0, refreshRateMax*2)
	for i := 0; i < refreshRateMax*2; i++ {
		if i%2 == 0 {
			steps = append(steps, fetchStep{err: entity.ErrAuthExpired})
		} else {
			steps = append(steps, fetchStep{result: &entity.FetchResult{Complete: true}})
		}
	}
	h.fetcher.steps = steps
	h.renewer.session = &entity.Session{Platform: entity.PlatformYuketang, Secret: mustSecret(t, "sid-new")}

	platforms := []entity.Platform{entity.PlatformYuketang}
	for i := 0; i < refreshRateMax; i++ {
		results := h.svc.RefreshSync(context.Background(), platforms)
		if results[0].Status != entity.RunSuccess {
			t.Fatalf("第 %d 次状态 = %s", i+1, results[0].Status)
		}
	}
	results := h.svc.RefreshSync(context.Background(), platforms)
	if results[0].Status != entity.RunRateLimited {
		t.Fatalf("第 7 次状态 = %s, want rate_limited", results[0].Status)
	}
	if h.renewer.calls != refreshRateMax {
		t.Fatalf("续期调用 = %d, want %d", h.renewer.calls, refreshRateMax)
	}
	if got := h.fetcher.callCount(); got != refreshRateMax*2 {
		t.Fatalf("抓取调用 = %d, want %d", got, refreshRateMax*2)
	}
}

// 桌面任务路径：受限时按一次正常刷新结束，状态为 rate_limited
func TestRateLimitStartRefreshFake(t *testing.T) {
	h, _ := newRateHarness(t)
	platforms := []entity.Platform{entity.PlatformYuketang}

	for i := 0; i < refreshRateMax; i++ {
		if _, err := h.svc.StartRefresh(context.Background(), platforms); err != nil {
			t.Fatal(err)
		}
		if statuses := h.waitFinishedStatuses(t); statuses["yuketang"] != string(entity.RunSuccess) {
			t.Fatalf("第 %d 次状态 = %s", i+1, statuses["yuketang"])
		}
	}

	if _, err := h.svc.StartRefresh(context.Background(), platforms); err != nil {
		t.Fatal(err)
	}
	statuses := h.waitFinishedStatuses(t)
	if statuses["yuketang"] != string(entity.RunRateLimited) {
		t.Fatalf("第 7 次状态 = %s, want rate_limited", statuses["yuketang"])
	}
	if got := h.fetcher.callCount(); got != refreshRateMax {
		t.Fatalf("抓取调用 = %d, want %d", got, refreshRateMax)
	}
	h.runs.mu.Lock()
	created := len(h.runs.created)
	h.runs.mu.Unlock()
	if created != refreshRateMax {
		t.Fatalf("刷新记录 = %d, want %d", created, refreshRateMax)
	}
}

func TestRateLimitFakeRefreshCancelDuringDelay(t *testing.T) {
	h, now := newRateHarness(t)
	started := make([]time.Time, 0, refreshRateMax)
	for i := 0; i < refreshRateMax; i++ {
		started = append(started, now.Add(-time.Duration(i)*time.Second))
	}
	seedRuns(t, h.runs, entity.PlatformYuketang, started)
	h.svc.fakeRefreshDelay = time.Second

	start, err := h.svc.StartRefresh(context.Background(), []entity.Platform{entity.PlatformYuketang})
	if err != nil {
		t.Fatal(err)
	}
	if err := h.svc.CancelRefresh(start.JobID); err != nil {
		t.Fatal(err)
	}

	statuses := h.waitFinishedStatuses(t)
	if statuses["yuketang"] != string(entity.RunCanceled) {
		t.Fatalf("取消假刷新的状态 = %s, want canceled", statuses["yuketang"])
	}
}

// 真实刷新结束后清理一次；纯假刷新任务不清理
func TestRateLimitPruneAfterRealRefreshOnly(t *testing.T) {
	h, now := newRateHarness(t)

	if _, err := h.svc.StartRefresh(context.Background(), []entity.Platform{entity.PlatformYuketang}); err != nil {
		t.Fatal(err)
	}
	h.waitFinishedStatuses(t)
	if h.runs.pruneCalls != 1 || h.runs.pruneKeep != refreshRunsKeepPerPlatform {
		t.Fatalf("清理调用 = %d, keep = %d", h.runs.pruneCalls, h.runs.pruneKeep)
	}

	started := make([]time.Time, 0, refreshRateMax)
	for i := 0; i < refreshRateMax; i++ {
		started = append(started, now.Add(-time.Duration(i)*time.Second))
	}
	seedRuns(t, h.runs, entity.PlatformYuketang, started)

	if _, err := h.svc.StartRefresh(context.Background(), []entity.Platform{entity.PlatformYuketang}); err != nil {
		t.Fatal(err)
	}
	statuses := h.waitFinishedStatuses(t)
	if statuses["yuketang"] != string(entity.RunRateLimited) {
		t.Fatalf("状态 = %s, want rate_limited", statuses["yuketang"])
	}
	if h.runs.pruneCalls != 1 {
		t.Fatalf("纯假刷新不应清理: %d", h.runs.pruneCalls)
	}
}
