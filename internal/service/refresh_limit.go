package service

import (
	"context"
	"time"

	"catcher/internal/domain/entity"
)

const (
	// refreshRateWindow 是滑动窗口长度
	refreshRateWindow = time.Minute
	// refreshRateMax 是每个平台在窗口内允许的真实抓取次数
	refreshRateMax = 6
	// refreshRunsKeepPerPlatform 是每个平台保留的刷新记录条数
	refreshRunsKeepPerPlatform = 100
)

// RateLimitMessage 是命令行在限流时返回的说明
const RateLimitMessage = "刷新过于频繁，请稍后再试"

// rateLimitRetryAfter 返回距离下一次可刷新的等待时间
// 0 表示允许；err 表示无法读取记录，由调用方决定放行
func (s *Service) rateLimitRetryAfter(ctx context.Context, p entity.Platform) (time.Duration, error) {
	if s.runs == nil {
		return 0, nil
	}
	starts, err := s.runs.RecentStarts(ctx, p, refreshRateMax)
	if err != nil {
		return 0, err
	}
	if len(starts) < refreshRateMax {
		return 0, nil
	}
	remain := refreshRateWindow - s.now().Sub(starts[refreshRateMax-1])
	if remain <= 0 {
		return 0, nil
	}
	return remain, nil
}

// waitFakeRefresh 让假刷新保留一次刷新的时间感；ctx 取消时返回 false
func (s *Service) waitFakeRefresh(ctx context.Context) bool {
	if s.fakeRefreshDelay <= 0 {
		return true
	}
	timer := time.NewTimer(s.fakeRefreshDelay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

// PruneRuns 按保留策略清理旧的刷新记录，启动时调用
func (s *Service) PruneRuns(ctx context.Context) {
	if s.runs == nil {
		return
	}
	if err := s.runs.PruneRuns(ctx, refreshRunsKeepPerPlatform); err != nil {
		s.logger.Warn("清理刷新记录失败", "error", err)
	}
}

// pruneAfterJob 在任务至少有一次真实抓取时清理旧记录
// 使用独立的 background context，任务被取消时也能完成
func (s *Service) pruneAfterJob(results []PlatformResult) {
	realRuns := false
	for _, result := range results {
		if result.Run.ID > 0 {
			realRuns = true
			break
		}
	}
	if !realRuns {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	s.PruneRuns(ctx)
}
