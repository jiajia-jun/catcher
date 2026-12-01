// Package service 编排业务用例，依赖 domain 定义的端口
// 具体实现在 cmd/app 中注入
package service

import (
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"time"

	"catcher/internal/domain"
	"catcher/internal/domain/entity"
	"catcher/pkg/config"
	"catcher/pkg/logger"
)

// Counts 是作业统计，unknown 单独计数
type Counts struct {
	OpenUnsubmitted    int
	OverdueUnsubmitted int
	Unknown            int
	Submitted          int
}

// Bootstrap 是首屏所需的聚合数据
type Bootstrap struct {
	Accounts []entity.Account
	Counts   map[entity.Platform]Counts
	Stats    Counts
	LastRuns map[entity.Platform]entity.FetchRun
	DataDir  string
	Version  string
}

// PlatformLocker 是平台维度的跨进程互斥
// TryLock 拿不到锁时返回 ok=false；实现为 nil 时退化为不加锁
type PlatformLocker interface {
	TryLock(platform entity.Platform) (release func(), ok bool, err error)
}

// Deps 是 Service 的依赖集合，由 cmd/app 装配
type Deps struct {
	Accounts    domain.AccountRepository
	Sessions    domain.SessionRepository
	Credentials domain.CredentialRepository
	Assignments domain.AssignmentRepository
	Runs        domain.FetchRunRepository
	Locker      PlatformLocker

	Fetchers       map[entity.Platform]domain.Fetcher
	Renewers       map[entity.Platform]domain.SessionRenewer
	Authenticators map[entity.Platform]domain.PasswordAuthenticator
	QRLogins       map[entity.Platform]domain.QRLogin
	Importer       domain.SessionImporter
	Releases       domain.ReleaseChecker

	Config   *config.App
	DataDir  string
	Version  string
	FirstRun bool
	// DevMode 为 true 时启动后的自动更新检查直接跳过，手动检查不受影响
	DevMode bool
	Logger  logger.Logger
	Now     func() time.Time
}

type Service struct {
	accounts    domain.AccountRepository
	sessions    domain.SessionRepository
	credentials domain.CredentialRepository
	assignments domain.AssignmentRepository
	runs        domain.FetchRunRepository
	locker      PlatformLocker

	fetchers       map[entity.Platform]domain.Fetcher
	renewers       map[entity.Platform]domain.SessionRenewer
	authenticators map[entity.Platform]domain.PasswordAuthenticator
	qrLogins       map[entity.Platform]domain.QRLogin
	importer       domain.SessionImporter
	releases       domain.ReleaseChecker

	cfgMu    sync.RWMutex
	cfg      *config.App
	dataDir  string
	version  string
	firstRun bool
	devMode  bool
	now      func() time.Time
	logger   logger.Logger

	// fakeRefreshDelay 是桌面版假刷新保留的时间感，测试可置 0
	fakeRefreshDelay time.Duration

	emitMu sync.RWMutex
	emit   func(name string, payload any)

	jobsMu      sync.Mutex
	refreshJobs map[string]*refreshJob
	running     map[entity.Platform]string
	loginJobs   map[string]*loginJob
}

func New(d Deps) *Service {
	s := &Service{
		accounts:       d.Accounts,
		sessions:       d.Sessions,
		credentials:    d.Credentials,
		assignments:    d.Assignments,
		runs:           d.Runs,
		locker:         d.Locker,
		fetchers:       d.Fetchers,
		renewers:       d.Renewers,
		authenticators: d.Authenticators,
		qrLogins:       d.QRLogins,
		importer:       d.Importer,
		releases:       d.Releases,
		cfg:            d.Config,
		dataDir:        d.DataDir,
		version:        d.Version,
		firstRun:       d.FirstRun,
		devMode:        d.DevMode,
		now:            d.Now,
		logger:         d.Logger,

		fakeRefreshDelay: 400 * time.Millisecond,

		refreshJobs: make(map[string]*refreshJob),
		running:     make(map[entity.Platform]string),
		loginJobs:   make(map[string]*loginJob),
	}
	if s.fetchers == nil {
		s.fetchers = make(map[entity.Platform]domain.Fetcher)
	}
	if s.renewers == nil {
		s.renewers = make(map[entity.Platform]domain.SessionRenewer)
	}
	if s.authenticators == nil {
		s.authenticators = make(map[entity.Platform]domain.PasswordAuthenticator)
	}
	if s.qrLogins == nil {
		s.qrLogins = make(map[entity.Platform]domain.QRLogin)
	}
	if s.now == nil {
		s.now = time.Now
	}
	if s.logger == nil {
		s.logger = logger.Discard()
	}
	return s
}

// SetEmitter 注入事件出口，handle 在 Wails 启动后调用一次
func (s *Service) SetEmitter(emit func(name string, payload any)) {
	s.emitMu.Lock()
	s.emit = emit
	s.emitMu.Unlock()
}

func (s *Service) emitEvent(name string, payload any) {
	s.emitMu.RLock()
	emit := s.emit
	s.emitMu.RUnlock()
	if emit != nil {
		emit(name, payload)
	}
}

// Bootstrap 读取账号、active 作业与每平台最近一次刷新，并按平台聚合统计
// termOnly 为 true 时只统计本学期的作业，与列表口径保持一致
func (s *Service) Bootstrap(ctx context.Context, termOnly bool) (*Bootstrap, error) {
	accounts, err := s.accounts.ListAccounts(ctx)
	if err != nil {
		return nil, err
	}
	filter := s.resolveTerm(entity.AssignmentFilter{ShowSubmitted: true, TermOnly: termOnly})
	items, err := s.assignments.ListAssignments(ctx, filter)
	if err != nil {
		return nil, err
	}

	counts := make(map[entity.Platform]Counts, len(entity.AllPlatforms()))
	for _, p := range entity.AllPlatforms() {
		counts[p] = Counts{}
	}

	now := s.now()
	var stats Counts
	for _, item := range items {
		c := counts[item.Platform]
		addCount(&c, item, now)
		counts[item.Platform] = c
		addCount(&stats, item, now)
	}

	lastRuns := map[entity.Platform]entity.FetchRun{}
	if s.runs != nil {
		lastRuns, err = s.runs.LatestRuns(ctx)
		if err != nil {
			return nil, err
		}
	}

	return &Bootstrap{
		Accounts: accounts,
		Counts:   counts,
		Stats:    stats,
		LastRuns: lastRuns,
		DataDir:  s.dataDir,
		Version:  s.version,
	}, nil
}

func addCount(c *Counts, item entity.Assignment, now time.Time) {
	switch item.EffectiveStatus() {
	case entity.StatusSubmitted:
		c.Submitted++
	case entity.StatusUnsubmitted:
		if entity.PhaseOf(item.Deadline, now) == entity.PhaseClosed {
			c.OverdueUnsubmitted++
		} else {
			c.OpenUnsubmitted++
		}
	default:
		c.Unknown++
	}
}

// Accounts 返回每个平台一行账号，供命令行判断从未登录的平台
func (s *Service) Accounts(ctx context.Context) ([]entity.Account, error) {
	return s.accounts.ListAccounts(ctx)
}

// ListAssignments 返回符合筛选条件的作业
func (s *Service) ListAssignments(ctx context.Context, filter entity.AssignmentFilter) ([]entity.Assignment, error) {
	return s.assignments.ListAssignments(ctx, s.resolveTerm(filter))
}

// SetAssignmentStatus 写入或清除一条作业的手动状态
// status 为 nil 表示恢复平台值
func (s *Service) SetAssignmentStatus(ctx context.Context, id int64,
	status *entity.SubmissionStatus) (entity.Assignment, error) {
	if id <= 0 {
		return entity.Assignment{}, fmt.Errorf("缺少作业 id")
	}
	if status != nil && *status != entity.StatusSubmitted && *status != entity.StatusUnsubmitted {
		return entity.Assignment{}, fmt.Errorf("手动状态只能是已提交或未提交")
	}
	return s.assignments.SetManualStatus(ctx, id, status, s.now())
}

// resolveTerm 把「只看本学期」换算成具体的截止时间下界
// 学期起点按 9 月 1 日、东八区计算，由 service 决定，仓储只认绝对时刻
func (s *Service) resolveTerm(filter entity.AssignmentFilter) entity.AssignmentFilter {
	if !filter.TermOnly {
		return filter
	}
	start := entity.SemesterStart(s.now())
	filter.DeadlineFrom = &start
	return filter
}

// FetchIssues 返回某次刷新的问题明细
func (s *Service) FetchIssues(ctx context.Context, runID int64) ([]entity.FetchIssue, error) {
	if s.runs == nil {
		return nil, nil
	}
	return s.runs.ListIssues(ctx, runID)
}

// Settings 返回配置副本
func (s *Service) Settings() config.App {
	s.cfgMu.RLock()
	defer s.cfgMu.RUnlock()
	if s.cfg == nil {
		return config.Default()
	}
	return *s.cfg
}

// EnabledPlatforms 返回「刷新全部」勾选的平台；未配置时等于全部平台
func (s *Service) EnabledPlatforms() []entity.Platform {
	s.cfgMu.RLock()
	defer s.cfgMu.RUnlock()
	return s.enabledPlatformsLocked()
}

func (s *Service) enabledPlatformsLocked() []entity.Platform {
	if s.cfg == nil {
		return entity.AllPlatforms()
	}
	seen := make(map[entity.Platform]struct{}, len(s.cfg.UI.EnabledPlatforms))
	out := make([]entity.Platform, 0, len(s.cfg.UI.EnabledPlatforms))
	for _, raw := range s.cfg.UI.EnabledPlatforms {
		p := entity.Platform(raw)
		if !p.Valid() {
			continue
		}
		if _, ok := seen[p]; ok {
			continue
		}
		seen[p] = struct{}{}
		out = append(out, p)
	}
	if len(out) == 0 {
		return entity.AllPlatforms()
	}
	return out
}

// SetEnabledPlatforms 保存「刷新全部」勾选的平台，至少保留一个
func (s *Service) SetEnabledPlatforms(platforms []entity.Platform) error {
	if len(platforms) == 0 {
		return fmt.Errorf("至少保留一个参与刷新的平台")
	}
	seen := make(map[entity.Platform]struct{}, len(platforms))
	values := make([]string, 0, len(platforms))
	for _, p := range platforms {
		if !p.Valid() {
			return fmt.Errorf("未知平台 %q", p)
		}
		if _, ok := seen[p]; ok {
			continue
		}
		seen[p] = struct{}{}
		values = append(values, string(p))
	}

	s.cfgMu.Lock()
	defer s.cfgMu.Unlock()
	if s.cfg == nil {
		return fmt.Errorf("配置不可用")
	}
	// 写盘失败时回滚内存值，保证界面与文件一致
	prev := s.cfg.UI.EnabledPlatforms
	s.cfg.UI.EnabledPlatforms = values
	if err := s.saveConfigLocked(); err != nil {
		s.cfg.UI.EnabledPlatforms = prev
		return err
	}
	return nil
}

// ChangelogSeenVersion 返回用户已读更新日志的版本号
func (s *Service) ChangelogSeenVersion() string {
	s.cfgMu.RLock()
	defer s.cfgMu.RUnlock()
	if s.cfg == nil {
		return ""
	}
	return s.cfg.UI.ChangelogSeenVersion
}

// MarkChangelogSeen 把当前版本记为已读更新日志
func (s *Service) MarkChangelogSeen() error {
	s.cfgMu.Lock()
	defer s.cfgMu.Unlock()
	if s.cfg == nil {
		return fmt.Errorf("配置不可用")
	}
	prev := s.cfg.UI.ChangelogSeenVersion
	s.cfg.UI.ChangelogSeenVersion = s.version
	if err := s.saveConfigLocked(); err != nil {
		s.cfg.UI.ChangelogSeenVersion = prev
		return err
	}
	return nil
}

// saveConfigLocked 把当前配置写回数据目录，调用方持有 cfgMu 写锁
func (s *Service) saveConfigLocked() error {
	if s.dataDir == "" {
		return fmt.Errorf("数据目录未配置")
	}
	path := filepath.Join(s.dataDir, config.FileName+"."+config.FileExt)
	return s.cfg.Save(path)
}

func (s *Service) DataDir() string { return s.dataDir }
func (s *Service) Version() string { return s.version }
func (s *Service) FirstRun() bool  { return s.firstRun }

// OpenDataDir 在资源管理器中打开数据目录
func (s *Service) OpenDataDir(_ context.Context) error {
	if runtime.GOOS != "windows" {
		return fmt.Errorf("当前平台不支持打开目录: %s", runtime.GOOS)
	}
	cmd := exec.Command("explorer.exe", s.dataDir)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("打开数据目录失败: %w", err)
	}
	go func() { _ = cmd.Wait() }()
	return nil
}
