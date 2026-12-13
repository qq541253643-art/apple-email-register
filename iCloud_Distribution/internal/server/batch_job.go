package server

import (
	"encoding/json"
	"fmt"
	"log"
	"math/rand"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"icloud_distribution/internal/hme"
)

// 服务端批量任务。
//
// 硬约束(按北京时间):
//   - 任意滚动 30 分钟最多创建 5 个
//   - 自然日最多创建 50 个
//   - 单账号别名总数不超过 700 个
//
// 约束允许时,间隔在 12–25 分钟之间随机;每成功 4 个额外休息 40–80 分钟。
// 任务状态落盘到 data/batch_jobs.json,面板重启后运行中的任务会自动恢复。
const (
	batchWindow     = 30 * time.Minute
	batchWindowMax  = 3 // 用户口径硬上限是 5,这里留出余量
	batchDailyMax   = 35
	batchAccountMax = 700
	batchGapMin     = 12 * time.Minute
	batchGapMax     = 25 * time.Minute
	batchRestAfter  = 4
)

var batchLocation = func() *time.Location {
	if loc, err := time.LoadLocation("Asia/Shanghai"); err == nil {
		return loc
	}
	return time.FixedZone("CST", 8*3600)
}()

type batchJob struct {
	mu          sync.Mutex
	accountID   string
	prefix      string
	targetTotal int // >0 表示创建到该总数为止
	count       int // targetTotal 为 0 时,本任务新建数量
	total       int
	dailyMax    int // 本任务每天最多创建数量

	done                int
	succeeded           int
	failed              int
	consecutiveFailures int
	transientFailures   int
	current             int
	status              string // running / completed / stopped / failed
	message             string
	nextRun             time.Time
	results             []batchResult
	startedAt           time.Time
	updatedAt           time.Time

	accountTotal   int
	history        []time.Time // 最近窗口内的创建时间(含任务开始前已有)
	rollingHistory []time.Time // 最近 24 小时内的创建时间
	day            string
	dayCount       int
	rateLimitStep  int
	cooldownUntil  time.Time
	cooldownReason string
	sinceRest      int

	stopCh   chan struct{}
	stopOnce sync.Once
}

type batchJobView struct {
	AccountID    string        `json:"account_id"`
	TargetTotal  int           `json:"target_total"`
	DailyMax     int           `json:"daily_max"`
	AccountTotal int           `json:"account_total"`
	Total        int           `json:"total"`
	Done         int           `json:"done"`
	Succeeded    int           `json:"succeeded"`
	Failed       int           `json:"failed"`
	Status       string        `json:"status"`
	Message      string        `json:"message,omitempty"`
	NextRunAt    string        `json:"next_run_at,omitempty"`
	StartedAt    string        `json:"started_at,omitempty"`
	UpdatedAt    string        `json:"updated_at,omitempty"`
	Today        int           `json:"today"`
	Rolling24h   int           `json:"rolling_24h"`
	RollingMax   int           `json:"rolling_max"`
	Results      []batchResult `json:"results"`
}

type persistedBatch struct {
	AccountID      string        `json:"account_id"`
	Prefix         string        `json:"prefix,omitempty"`
	TargetTotal    int           `json:"target_total,omitempty"`
	DailyMax       int           `json:"daily_max,omitempty"`
	Count          int           `json:"count,omitempty"`
	Total          int           `json:"total"`
	Done           int           `json:"done"`
	Succeeded      int           `json:"succeeded"`
	Failed         int           `json:"failed"`
	AccountTotal   int           `json:"account_total"`
	Day            string        `json:"day,omitempty"`
	DayCount       int           `json:"day_count"`
	RateLimitStep  int           `json:"rate_limit_step,omitempty"`
	CooldownUntil  time.Time     `json:"cooldown_until,omitempty"`
	CooldownReason string        `json:"cooldown_reason,omitempty"`
	SinceRest      int           `json:"since_rest,omitempty"`
	Status         string        `json:"status"`
	Message        string        `json:"message,omitempty"`
	Results        []batchResult `json:"results"`
	StartedAt      time.Time     `json:"started_at"`
	UpdatedAt      time.Time     `json:"updated_at"`
}

func (j *batchJob) view() batchJobView {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.pruneRollingLocked(time.Now())
	dailyMax := j.dailyMax
	if dailyMax <= 0 {
		dailyMax = batchDailyMax
	}
	results := make([]batchResult, len(j.results))
	copy(results, j.results)
	next := ""
	if !j.nextRun.IsZero() {
		next = j.nextRun.Format(time.RFC3339)
	}
	return batchJobView{
		AccountID:    j.accountID,
		TargetTotal:  j.targetTotal,
		DailyMax:     j.dailyMax,
		AccountTotal: j.accountTotal,
		Total:        j.total,
		Done:         j.done,
		Succeeded:    j.succeeded,
		Failed:       j.failed,
		Status:       j.status,
		Message:      j.message,
		NextRunAt:    next,
		StartedAt:    j.startedAt.Format(time.RFC3339),
		UpdatedAt:    j.updatedAt.Format(time.RFC3339),
		Today:        j.dayCount,
		Rolling24h:   len(j.rollingHistory),
		RollingMax:   dailyMax,
		Results:      results,
	}
}

func (j *batchJob) snapshot() persistedBatch {
	j.mu.Lock()
	defer j.mu.Unlock()
	results := make([]batchResult, len(j.results))
	copy(results, j.results)
	return persistedBatch{
		AccountID:      j.accountID,
		Prefix:         j.prefix,
		TargetTotal:    j.targetTotal,
		DailyMax:       j.dailyMax,
		Count:          j.count,
		Total:          j.total,
		Done:           j.done,
		Succeeded:      j.succeeded,
		Failed:         j.failed,
		AccountTotal:   j.accountTotal,
		Day:            j.day,
		DayCount:       j.dayCount,
		RateLimitStep:  j.rateLimitStep,
		CooldownUntil:  j.cooldownUntil,
		CooldownReason: j.cooldownReason,
		SinceRest:      j.sinceRest,
		Status:         j.status,
		Message:        j.message,
		Results:        results,
		StartedAt:      j.startedAt,
		UpdatedAt:      j.updatedAt,
	}
}

func (j *batchJob) requestStop() {
	j.stopOnce.Do(func() {
		close(j.stopCh)
	})
}

func (j *batchJob) stopped() bool {
	select {
	case <-j.stopCh:
		return true
	default:
		return false
	}
}

func (j *batchJob) record(index int, label string, res *hme.CreateResult, err error) int {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.done++
	now := time.Now()
	j.updatedAt = now
	if err != nil {
		j.failed++
		msg := err.Error()
		switch {
		case isRateLimitError(msg):
			j.rollingHistory = append(j.rollingHistory, now)
			j.transientFailures = 0
			j.rateLimitStep++
			if j.rateLimitStep > 6 {
				j.rateLimitStep = 6
			}
			cooldown := 2 * time.Hour * (1 << uint(j.rateLimitStep-1))
			if cooldown > 12*time.Hour {
				cooldown = 12 * time.Hour
			}
			j.cooldownUntil = now.Add(cooldown)
			j.cooldownReason = "rate_limit"
		case isTransientError(msg):
			// 连接类临时错误不占用每天/滚动额度,只做短暂冷却。
			j.transientFailures++
			j.cooldownUntil = now.Add(randomDuration(30*time.Minute, 60*time.Minute))
			j.cooldownReason = "transient"
		default:
			j.rollingHistory = append(j.rollingHistory, now)
			j.transientFailures = 0
			j.consecutiveFailures++
		}
		j.results = append(j.results, batchResult{Index: index, Label: label, Error: err.Error()})
		return j.consecutiveFailures
	}
	j.succeeded++
	j.consecutiveFailures = 0
	j.transientFailures = 0
	j.rateLimitStep = 0
	j.cooldownUntil = time.Time{}
	j.cooldownReason = ""
	j.sinceRest++
	j.accountTotal++
	j.rollDayLocked(now)
	j.history = append(j.history, now)
	j.rollingHistory = append(j.rollingHistory, now)
	j.dayCount++
	j.results = append(j.results, batchResult{Index: index, Success: true, Email: res.Email, Label: res.Label})
	return 0
}

func (j *batchJob) finish(status, message string) {
	j.mu.Lock()
	if j.status == "running" {
		j.status = status
		j.message = message
		j.updatedAt = time.Now()
	}
	j.mu.Unlock()
}

func (j *batchJob) statusOf() string {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.status
}

func (j *batchJob) transientCount() int {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.transientFailures
}

// limitReached 返回账号是否已到本次目标或 700 个硬上限。
func (j *batchJob) limitReached() (bool, int) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.accountTotal >= batchAccountMax {
		return true, j.accountTotal
	}
	if j.targetTotal > 0 && j.accountTotal >= j.targetTotal {
		return true, j.accountTotal
	}
	return false, j.accountTotal
}

func (j *batchJob) rollDayLocked(now time.Time) {
	today := now.In(batchLocation).Format("2006-01-02")
	if j.day != today {
		j.day = today
		j.dayCount = 0
	}
}

func (j *batchJob) pruneRollingLocked(now time.Time) {
	cutoff := now.Add(-24 * time.Hour)
	keep := 0
	for keep < len(j.rollingHistory) && j.rollingHistory[keep].Before(cutoff) {
		keep++
	}
	if keep > 0 {
		j.rollingHistory = append([]time.Time(nil), j.rollingHistory[keep:]...)
	}
}

// nextDelay 计算下一次创建前的等待时间。
func (j *batchJob) nextDelay(first bool) time.Duration {
	j.mu.Lock()
	defer j.mu.Unlock()
	now := time.Now()
	j.rollDayLocked(now)

	if !j.cooldownUntil.IsZero() && now.Before(j.cooldownUntil) {
		next := j.cooldownUntil.Add(randomDuration(0, 5*time.Minute))
		j.nextRun = next
		if j.cooldownReason == "transient" {
			j.message = "连接 iCloud 失败,等待短暂冷却后重试"
		} else {
			j.message = "Apple 正在限流,等待冷却后重试"
		}
		return next.Sub(now)
	}

	dailyMax := j.dailyMax
	if dailyMax <= 0 {
		dailyMax = batchDailyMax
	}
	j.pruneRollingLocked(now)
	if len(j.rollingHistory) >= dailyMax {
		allowed := j.rollingHistory[0].Add(24 * time.Hour).Add(randomDuration(0, 5*time.Minute))
		if allowed.Before(now) {
			allowed = now.Add(randomDuration(30*time.Second, 2*time.Minute))
		}
		j.nextRun = allowed
		j.message = fmt.Sprintf("滚动 24 小时尝试已达 %d 次上限,等待最早一批滚出窗口", dailyMax)
		return allowed.Sub(now)
	}

	cutoff := now.Add(-batchWindow)
	keep := 0
	for keep < len(j.history) && j.history[keep].Before(cutoff) {
		keep++
	}
	if keep > 0 {
		j.history = append([]time.Time(nil), j.history[keep:]...)
	}

	if j.dayCount >= dailyMax {
		next := nextLocalMidnight(now).Add(randomDuration(0, 30*time.Minute))
		j.nextRun = next
		j.message = fmt.Sprintf("今天已创建 %d 个,达到每日上限,等待明天继续", j.dayCount)
		return next.Sub(now)
	}

	if len(j.history) >= batchWindowMax {
		allowed := j.history[0].Add(batchWindow).Add(randomDuration(0, 5*time.Minute))
		if allowed.Before(now) {
			allowed = now.Add(randomDuration(30*time.Second, 2*time.Minute))
		}
		j.nextRun = allowed
		j.message = "已达到每 30 分钟 3 个的保守上限,等待窗口释放"
		return allowed.Sub(now)
	}

	if j.sinceRest >= batchRestAfter {
		rest := randomDuration(40*time.Minute, 80*time.Minute)
		j.sinceRest = 0
		j.nextRun = now.Add(rest)
		j.message = fmt.Sprintf("已连续创建 %d 个,休息一段时间再继续", batchRestAfter)
		return rest
	}

	gap := randomDuration(batchGapMin, batchGapMax)
	if first {
		gap = randomDuration(0, 20*time.Second)
	}
	j.nextRun = now.Add(gap)
	j.message = ""
	return gap
}

func (j *batchJob) wait(d time.Duration) bool {
	if d <= 0 {
		return !j.stopped()
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return !j.stopped()
	case <-j.stopCh:
		return false
	}
}

func nextLocalMidnight(now time.Time) time.Time {
	t := now.In(batchLocation)
	y, m, d := t.Date()
	return time.Date(y, m, d+1, 0, 0, 0, 0, batchLocation)
}

func randomDuration(min, max time.Duration) time.Duration {
	if max <= min {
		return min
	}
	return min + time.Duration(rand.Int63n(int64(max-min)))
}

type startBatchJobReq struct {
	TargetTotal int    `json:"target_total"`
	DailyMax    int    `json:"daily_max"`
	Count       int    `json:"count"`
	LabelPrefix string `json:"label_prefix"`
}

func (s *Server) startBatchJob(c *gin.Context) {
	id := c.Param("id")
	var req startBatchJobReq
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, http.StatusBadRequest, "参数错误: "+err.Error())
		return
	}
	if req.TargetTotal == 0 && req.Count == 0 {
		fail(c, http.StatusBadRequest, "参数错误: target_total 或 count 至少填一个")
		return
	}
	if req.TargetTotal > batchAccountMax || req.Count > batchAccountMax {
		fail(c, http.StatusBadRequest, "单账号最多 700 个别名")
		return
	}
	dailyMax := req.DailyMax
	if dailyMax <= 0 {
		dailyMax = batchDailyMax
	}
	if dailyMax > 50 {
		dailyMax = 50
	}

	client, err := s.mgr.HMEClient(id, false)
	if err != nil {
		fail(c, http.StatusNotFound, err.Error())
		return
	}
	aliases, err := client.ListAliases()
	if err != nil {
		fail(c, http.StatusBadGateway, "读取现有别名失败,无法计算限额: "+err.Error())
		return
	}
	_ = s.mgr.SaveCookies(id, client.Cookies)

	job := &batchJob{
		accountID:   id,
		prefix:      req.LabelPrefix,
		targetTotal: req.TargetTotal,
		dailyMax:    dailyMax,
		count:       req.Count,
		status:      "running",
		startedAt:   time.Now(),
		updatedAt:   time.Now(),
		stopCh:      make(chan struct{}),
	}
	seedJob(job, aliases, time.Now())
	remaining := jobRemaining(job)
	if remaining <= 0 {
		job.mu.Lock()
		existing := job.accountTotal
		job.mu.Unlock()
		fail(c, http.StatusBadRequest,
			fmt.Sprintf("账号已有 %d 个别名,已达到或超过目标", existing))
		return
	}
	job.total = remaining
	job.results = make([]batchResult, 0, remaining)

	s.batchMu.Lock()
	if old, ok := s.batches[id]; ok && old.statusOf() == "running" {
		s.batchMu.Unlock()
		fail(c, http.StatusConflict, "该账号已有批量任务在运行,请等待完成或先停止")
		return
	}
	s.batches[id] = job
	s.batchMu.Unlock()
	s.saveBatchState()

	go s.runBatchJob(job, client, remaining)
	ok(c, job.view())
}

func jobRemaining(job *batchJob) int {
	job.mu.Lock()
	defer job.mu.Unlock()
	total := job.accountTotal
	if job.targetTotal > 0 {
		n := job.targetTotal - total
		if n < 0 {
			n = 0
		}
		if total+n > batchAccountMax {
			n = batchAccountMax - total
		}
		return n
	}
	n := job.count - job.succeeded
	if n < 0 {
		n = 0
	}
	if total+n > batchAccountMax {
		n = batchAccountMax - total
	}
	return n
}

// seedJob 用现有别名初始化总数、今日计数和最近 30 分钟窗口。
func seedJob(job *batchJob, aliases []hme.Alias, now time.Time) {
	today := now.In(batchLocation).Format("2006-01-02")
	var history []time.Time
	var rolling []time.Time
	dayCount := 0
	for _, a := range aliases {
		ts, ok := parseAliasCreateTime(a.CreatedAt)
		if !ok {
			continue
		}
		if ts.In(batchLocation).Format("2006-01-02") == today {
			dayCount++
		}
		if ts.After(now.Add(-batchWindow)) {
			history = append(history, ts)
		}
		if ts.After(now.Add(-24 * time.Hour)) {
			rolling = append(rolling, ts)
		}
	}
	sort.Slice(history, func(i, k int) bool { return history[i].Before(history[k]) })
	sort.Slice(rolling, func(i, k int) bool { return rolling[i].Before(rolling[k]) })
	job.mu.Lock()
	job.accountTotal = len(aliases)
	job.history = history
	job.rollingHistory = rolling
	job.day = today
	job.dayCount = dayCount
	job.mu.Unlock()
}

func parseAliasCreateTime(raw string) (time.Time, bool) {
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n <= 0 {
		return time.Time{}, false
	}
	if n < 1e12 {
		return time.Unix(n, 0), true
	}
	return time.UnixMilli(n), true
}

func (s *Server) runBatchJob(job *batchJob, client *hme.Client, iterations int) {
	created := 0
	maxAttempts := iterations + iterations/2 + 10
	aborted := false
	for attempt := 0; attempt < maxAttempts; attempt++ {
		if ok, total := job.limitReached(); ok {
			job.finish("completed", fmt.Sprintf("已达到目标,账号现有 %d 个别名", total))
			aborted = true
			break
		}
		if created >= iterations {
			break
		}
		if !job.wait(job.nextDelay(attempt == 0)) {
			job.finish("stopped", "已手动停止")
			aborted = true
			break
		}
		if job.stopped() {
			job.finish("stopped", "已手动停止")
			aborted = true
			break
		}

		job.mu.Lock()
		index := job.done + 1
		job.mu.Unlock()
		label := job.prefix
		if label != "" {
			label += " " + strconv.Itoa(index)
		}
		res, err := client.CreateAlias(label, 1)
		log.Printf("批量任务: 第 %d 个 -> %s", index, errOrEmail(res, err))
		fails := job.record(index, label, res, err)
		if err == nil {
			created++
			s.notifyProgress(job)
		}
		_ = s.mgr.SaveCookies(job.accountID, client.Cookies)
		s.saveBatchState()

		if err != nil {
			if isRateLimitError(err.Error()) {
				s.notifyError(job, "触发注册限流: "+err.Error())
			}
			if isSessionError(err.Error()) {
				s.notifyError(job, "iCloud 会话失效,任务已暂停,请重新授权")
				job.finish("failed", "iCloud 会话失效,请更新 Cookie 后重新开始")
				aborted = true
				break
			}
			if job.transientCount() >= 3 {
				s.notifyError(job, "连续 3 次连接 iCloud 失败,任务已暂停,请重新授权")
				job.finish("failed", "连续 3 次连接 iCloud 失败,请重新授权后再继续")
				aborted = true
				break
			}
			if fails >= 5 {
				s.notifyError(job, "连续失败 5 次,任务已停止,请检查账号")
				job.finish("failed", "连续失败 5 次,可能触发 iCloud 限流,任务已停止")
				aborted = true
				break
			}
		}
	}

	s.syncAliasStats(job.accountID, client, nil)
	_ = s.mgr.SaveCookies(job.accountID, client.Cookies)
	if !aborted {
		job.finish("completed", "")
		v := job.view()
		s.sendNotify(fmt.Sprintf("✅ iCloud 任务完成\n账号: %s\n总数: %d / %d", s.accountLabel(job.accountID), v.AccountTotal, v.TargetTotal), false)
	}
	s.saveBatchState()
}

func (s *Server) batchJobStatus(c *gin.Context) {
	id := c.Param("id")
	s.batchMu.Lock()
	job := s.batches[id]
	s.batchMu.Unlock()
	if job == nil {
		ok(c, batchJobView{AccountID: id, Status: "idle", Results: []batchResult{}})
		return
	}
	ok(c, job.view())
}

func (s *Server) stopBatchJob(c *gin.Context) {
	id := c.Param("id")
	s.batchMu.Lock()
	job := s.batches[id]
	s.batchMu.Unlock()
	if job == nil {
		fail(c, http.StatusNotFound, "没有批量任务")
		return
	}
	job.requestStop()
	job.finish("stopped", "已手动停止")
	s.saveBatchState()
	ok(c, job.view())
}

// autoResumeBatch 在重新授权或更新 Cookie 成功后,自动继续因连接/会话问题暂停的任务。
func (s *Server) autoResumeBatch(accountID string) {
	s.batchMu.Lock()
	job := s.batches[accountID]
	s.batchMu.Unlock()
	if job == nil {
		return
	}

	job.mu.Lock()
	if job.status != "failed" {
		job.mu.Unlock()
		return
	}
	msg := job.message
	if !strings.Contains(msg, "连接") && !strings.Contains(msg, "会话") &&
		!strings.Contains(msg, "授权") && !strings.Contains(msg, "Cookie") {
		job.mu.Unlock()
		return
	}
	job.status = "running"
	job.message = ""
	job.cooldownUntil = time.Time{}
	job.cooldownReason = ""
	job.transientFailures = 0
	job.consecutiveFailures = 0
	job.updatedAt = time.Now()
	job.mu.Unlock()

	log.Printf("批量任务: 账号 %s 重新授权成功,自动继续", accountID)
	s.sendNotify("▶️ iCloud 任务已恢复\n账号: "+s.accountLabel(accountID), false)
	go s.resumeBatchJob(job)
}

func (s *Server) batchFilePath() string {
	return filepath.Join(s.mgr.DataDir(), "batch_jobs.json")
}

// saveBatchState 把任务快照写入 data/batch_jobs.json。失败只记日志,不影响任务。
func (s *Server) saveBatchState() {
	s.batchFileMu.Lock()
	defer s.batchFileMu.Unlock()
	s.batchMu.Lock()
	jobs := make([]*batchJob, 0, len(s.batches))
	for _, j := range s.batches {
		jobs = append(jobs, j)
	}
	s.batchMu.Unlock()

	wrapper := struct {
		Jobs map[string]persistedBatch `json:"jobs"`
	}{Jobs: make(map[string]persistedBatch, len(jobs))}
	for _, j := range jobs {
		wrapper.Jobs[j.accountID] = j.snapshot()
	}
	raw, err := json.MarshalIndent(wrapper, "", "  ")
	if err != nil {
		return
	}
	tmp := s.batchFilePath() + ".tmp"
	if err := os.WriteFile(tmp, raw, 0600); err != nil {
		return
	}
	_ = os.Rename(tmp, s.batchFilePath())
}

// loadBatchState 在启动时恢复任务;运行中的任务自动继续。
func (s *Server) loadBatchState() {
	path := s.batchFilePath()
	raw, err := os.ReadFile(s.batchFilePath())
	if err != nil {
		log.Printf("批量任务: 无状态文件 %s (%v)", path, err)
		return
	}
	var wrapper struct {
		Jobs map[string]persistedBatch `json:"jobs"`
	}
	if err := json.Unmarshal(raw, &wrapper); err != nil {
		log.Printf("批量任务: 解析 %s 失败: %v", path, err)
		return
	}
	var resume []*batchJob
	for _, p := range wrapper.Jobs {
		job := &batchJob{
			accountID:      p.AccountID,
			prefix:         p.Prefix,
			targetTotal:    p.TargetTotal,
			dailyMax:       p.DailyMax,
			count:          p.Count,
			total:          p.Total,
			done:           p.Done,
			succeeded:      p.Succeeded,
			failed:         p.Failed,
			accountTotal:   p.AccountTotal,
			day:            p.Day,
			dayCount:       p.DayCount,
			rateLimitStep:  p.RateLimitStep,
			cooldownUntil:  p.CooldownUntil,
			cooldownReason: p.CooldownReason,
			sinceRest:      p.SinceRest,
			status:         p.Status,
			message:        p.Message,
			results:        p.Results,
			startedAt:      p.StartedAt,
			updatedAt:      p.UpdatedAt,
			stopCh:         make(chan struct{}),
		}
		if job.dailyMax <= 0 {
			job.dailyMax = batchDailyMax
		}
		s.batches[job.accountID] = job
		if job.status == "running" {
			resume = append(resume, job)
		}
	}
	for _, job := range resume {
		log.Printf("批量任务: 恢复账号 %s 的任务", job.accountID)
		go s.resumeBatchJob(job)
	}
}

func (s *Server) resumeBatchJob(job *batchJob) {
	client, err := s.mgr.HMEClient(job.accountID, false)
	if err != nil {
		log.Printf("批量任务: 恢复失败 (客户端): %v", err)
		job.finish("failed", "恢复任务失败: "+err.Error())
		s.saveBatchState()
		return
	}
	aliases, err := client.ListAliases()
	if err != nil {
		log.Printf("批量任务: 恢复失败 (读取别名): %v", err)
		job.finish("failed", "恢复任务失败: "+err.Error())
		s.saveBatchState()
		return
	}
	seedJob(job, aliases, time.Now())
	remaining := jobRemaining(job)
	log.Printf("批量任务: 账号 %s 现有 %d 个,剩余 %d", job.accountID, job.accountTotal, remaining)
	if remaining <= 0 {
		job.finish("completed", fmt.Sprintf("已达到目标,账号现有 %d 个别名", job.accountTotal))
		s.saveBatchState()
		return
	}
	job.mu.Lock()
	job.total = job.done + remaining
	job.mu.Unlock()
	s.runBatchJob(job, client, remaining)
}

func errOrEmail(res *hme.CreateResult, err error) string {
	if err != nil {
		return "失败: " + err.Error()
	}
	return res.Email
}

func isRateLimitError(msg string) bool {
	s := strings.ToLower(msg)
	return strings.Contains(s, "reached the limit") ||
		strings.Contains(s, "limit of addresses") ||
		strings.Contains(s, "too many") ||
		strings.Contains(s, "try again later") ||
		strings.Contains(s, "429")
}

// isTransientError 判断连接/网络类临时错误。这类错误不触发长时间注册冷却,
// 也不计入“连续失败 5 次停止”,而是短暂冷却后继续。
func isTransientError(msg string) bool {
	s := strings.ToLower(msg)
	for _, k := range []string{
		"cannot connect to icloud",
		"connection refused",
		"connection reset",
		"i/o timeout",
		"timeout",
		"no such host",
		"network is unreachable",
		"tls handshake",
		"eof",
		"连接失败",
	} {
		if strings.Contains(s, k) {
			return true
		}
	}
	return false
}
