package sqlite

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"catcher/internal/domain/entity"
)

func mustAccount(t *testing.T, repo *Repo, p entity.Platform) entity.Account {
	t.Helper()
	ctx := context.Background()
	if err := repo.EnsurePlatforms(ctx, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	account, err := repo.GetAccount(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	return *account
}

func TestFetchRunLifecycle(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	repo := NewRepo(db)
	account := mustYuketangAccount(t, repo)
	runs := NewFetchRunRepo(db)

	started := time.Date(2026, 10, 21, 12, 0, 0, 0, time.UTC)
	run := &entity.FetchRun{
		AccountID: account.ID,
		Platform:  entity.PlatformYuketang,
		StartedAt: started,
	}
	if err := runs.Create(ctx, run); err != nil {
		t.Fatal(err)
	}
	if run.ID == 0 {
		t.Fatal("Create 未回填 id")
	}
	if run.Status != entity.RunRunning {
		t.Fatalf("初始状态 = %s", run.Status)
	}

	latest, err := runs.LatestRuns(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := latest[entity.PlatformYuketang]; !ok || got.ID != run.ID {
		t.Fatalf("running 记录应出现在 LatestRuns: %#v", latest)
	}

	issues := []entity.FetchIssue{
		{Scope: entity.ScopeCourse, Ref: "1001", Kind: entity.IssueNetwork, Message: "超时"},
		{Scope: entity.ScopePlatform, Kind: entity.IssueParse, Message: "结构变化", RawPath: "raw/2026-10-21/x.http"},
	}
	run.Status = entity.RunPartial
	run.CoursesTotal = 3
	run.CoursesOK = 2
	run.ItemsSeen = 7
	run.ItemsUpserted = 6
	run.WarningCount = 2
	run.ErrorSummary = "部分课程失败"
	finished := started.Add(5 * time.Second)
	if err := runs.Finish(ctx, *run, issues, finished); err != nil {
		t.Fatal(err)
	}

	got, err := runs.ListIssues(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("issues = %d, want 2", len(got))
	}
	if got[0].Kind != entity.IssueNetwork || got[0].Ref != "1001" {
		t.Fatalf("issue[0] = %#v", got[0])
	}

	latest, err = runs.LatestRuns(ctx)
	if err != nil {
		t.Fatal(err)
	}
	stored := latest[entity.PlatformYuketang]
	if stored.Status != entity.RunPartial || stored.FinishedAt == nil || !stored.FinishedAt.Equal(finished) {
		t.Fatalf("刷新终态未写入: %#v", stored)
	}
	if stored.ItemsUpserted != 6 || stored.WarningCount != 2 {
		t.Fatalf("计数未写入: %#v", stored)
	}

	// 再跑一次，LatestRuns 取最新的
	next := &entity.FetchRun{AccountID: account.ID, Platform: entity.PlatformYuketang, StartedAt: finished}
	if err := runs.Create(ctx, next); err != nil {
		t.Fatal(err)
	}
	latest, err = runs.LatestRuns(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if latest[entity.PlatformYuketang].ID != next.ID {
		t.Fatal("LatestRuns 没有返回最近一条")
	}
}

func TestRecentStarts(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	repo := NewRepo(db)
	cx := mustAccount(t, repo, entity.PlatformChaoxing)
	yk := mustAccount(t, repo, entity.PlatformYuketang)
	runs := NewFetchRunRepo(db)

	base := time.Date(2026, 10, 21, 12, 0, 0, 0, time.UTC)
	entries := []struct {
		platform entity.Platform
		account  int64
		at       time.Time
		status   entity.RunStatus
	}{
		{entity.PlatformYuketang, yk.ID, base, entity.RunRunning},
		{entity.PlatformChaoxing, cx.ID, base.Add(time.Minute), entity.RunRunning},
		{entity.PlatformYuketang, yk.ID, base.Add(2 * time.Minute), entity.RunSuccess},
		{entity.PlatformYuketang, yk.ID, base.Add(3 * time.Minute), entity.RunFailed},
		{entity.PlatformYuketang, yk.ID, base.Add(4 * time.Minute), entity.RunCanceled},
	}
	for _, e := range entries {
		run := &entity.FetchRun{AccountID: e.account, Platform: e.platform, StartedAt: e.at, Status: e.status}
		if err := runs.Create(ctx, run); err != nil {
			t.Fatal(err)
		}
	}

	// 不同状态的记录都返回，只按平台过滤、按新到旧排序
	got, err := runs.RecentStarts(ctx, entity.PlatformYuketang, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 4 {
		t.Fatalf("记录数 = %d, want 4（学习通记录不应混入）", len(got))
	}
	for i, want := range []time.Time{
		base.Add(4 * time.Minute),
		base.Add(3 * time.Minute),
		base.Add(2 * time.Minute),
		base,
	} {
		if !got[i].Equal(want) {
			t.Fatalf("第 %d 条 = %s, want %s", i, got[i], want)
		}
	}

	limited, err := runs.RecentStarts(ctx, entity.PlatformYuketang, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(limited) != 2 || !limited[0].Equal(base.Add(4*time.Minute)) {
		t.Fatalf("limit 2 = %v", limited)
	}

	empty, err := runs.RecentStarts(ctx, entity.PlatformPigai, 6)
	if err != nil {
		t.Fatal(err)
	}
	if len(empty) != 0 {
		t.Fatalf("无记录平台 = %v", empty)
	}
}

func TestPruneRuns(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	repo := NewRepo(db)
	cx := mustAccount(t, repo, entity.PlatformChaoxing)
	yk := mustAccount(t, repo, entity.PlatformYuketang)
	runs := NewFetchRunRepo(db)

	base := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	var oldest, last *entity.FetchRun
	for i := 0; i < 105; i++ {
		run := &entity.FetchRun{AccountID: cx.ID, Platform: entity.PlatformChaoxing,
			StartedAt: base.Add(time.Duration(i) * time.Minute)}
		if err := runs.Create(ctx, run); err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			oldest = run
		}
		last = run
	}
	for i := 0; i < 3; i++ {
		run := &entity.FetchRun{AccountID: yk.ID, Platform: entity.PlatformYuketang,
			StartedAt: base.Add(time.Duration(i) * time.Minute)}
		if err := runs.Create(ctx, run); err != nil {
			t.Fatal(err)
		}
	}

	oldest.Status = entity.RunFailed
	oldest.ErrorSummary = "失败"
	if err := runs.Finish(ctx, *oldest,
		[]entity.FetchIssue{{Scope: entity.ScopePlatform, Kind: entity.IssueNetwork, Message: "超时"}},
		base.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}

	deadline := base.Add(48 * time.Hour)
	if _, err := repo.SaveSnapshot(ctx, entity.PersistInput{
		AccountID: cx.ID,
		Platform:  entity.PlatformChaoxing,
		RunID:     oldest.ID,
		At:        base,
		Result: entity.FetchResult{
			Complete: true,
			Courses:  []entity.Course{{Platform: entity.PlatformChaoxing, ExternalID: "c1", Name: "课程"}},
			Assignments: []entity.Assignment{{
				Platform:         entity.PlatformChaoxing,
				CourseExternalID: "c1",
				CourseName:       "课程",
				ExternalID:       "a1",
				DedupKey:         entity.ChaoxingDedupKey("c1", "a1"),
				Title:            "作业",
				Status:           entity.StatusUnknown,
				Deadline:         &deadline,
				DeadlineSource:   entity.DeadlinePlatformExact,
			}},
		},
	}); err != nil {
		t.Fatal(err)
	}

	if err := runs.PruneRuns(ctx, 100); err != nil {
		t.Fatal(err)
	}

	var cxCount, ykCount int
	if err := db.SQL().GetContext(ctx, &cxCount,
		`SELECT COUNT(*) FROM fetch_runs WHERE platform = ?`, string(entity.PlatformChaoxing)); err != nil {
		t.Fatal(err)
	}
	if err := db.SQL().GetContext(ctx, &ykCount,
		`SELECT COUNT(*) FROM fetch_runs WHERE platform = ?`, string(entity.PlatformYuketang)); err != nil {
		t.Fatal(err)
	}
	if cxCount != 100 || ykCount != 3 {
		t.Fatalf("记录数 = chaoxing %d / yuketang %d, want 100 / 3", cxCount, ykCount)
	}

	latest, err := runs.LatestRuns(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if latest[entity.PlatformChaoxing].ID != last.ID {
		t.Fatalf("最新记录被删除: %d, want %d", latest[entity.PlatformChaoxing].ID, last.ID)
	}

	issues, err := runs.ListIssues(ctx, oldest.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(issues) != 0 {
		t.Fatalf("被删记录的问题明细应级联删除: %#v", issues)
	}

	// 指向被删记录的作业 last_run_id 置空
	var lastRunID sql.NullInt64
	if err := db.SQL().GetContext(ctx, &lastRunID,
		`SELECT last_run_id FROM assignments LIMIT 1`); err != nil {
		t.Fatal(err)
	}
	if lastRunID.Valid {
		t.Fatalf("last_run_id = %d, want NULL", lastRunID.Int64)
	}
}

func TestFetchRunFinishRejectsRunning(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	repo := NewRepo(db)
	account := mustYuketangAccount(t, repo)
	runs := NewFetchRunRepo(db)

	run := &entity.FetchRun{AccountID: account.ID, Platform: entity.PlatformYuketang, StartedAt: time.Now().UTC()}
	if err := runs.Create(ctx, run); err != nil {
		t.Fatal(err)
	}
	if err := runs.Finish(ctx, *run, nil, time.Now().UTC()); err == nil {
		t.Fatal("running 不能作为终态写入")
	}
}
