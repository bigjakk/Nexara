package handlers

import (
	"context"
	"errors"
	"sort"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/proxmox"
	"github.com/bigjakk/nexara/internal/redact"
)

// GetPBSNodeRRD handles GET /api/v1/pbs-servers/:pbs_id/rrd: the server's own
// RRD series, as PBS's Server Status charts read them. Both parameters are
// PBS's required ones and are forwarded as given.
func (h *BackupHandler) GetPBSNodeRRD(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	if _, err := h.requirePBSHostPerm(c, pbsID, "view"); err != nil {
		return err
	}
	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}
	ctx, cancel := h.readContext(c)
	defer cancel()

	entries, err := client.GetNodeRRD(ctx, p.String("timeframe"), p.String("cf"))
	if err != nil {
		return mapPBSHostError(err, "status")
	}
	return RespondItems(c, entries)
}

const (
	// pbsSummaryPage is how many tasks one read of the summary asks PBS for, and
	// pbsSummaryMaxPages how many reads it makes: the summary covers at most
	// pbsSummaryPage*pbsSummaryMaxPages tasks and says truncated beyond that.
	pbsSummaryPage     = 5000
	pbsSummaryMaxPages = 20
	// pbsLongestTasks is how many of the longest tasks PBS's Dashboard lists.
	pbsLongestTasks = 10
)

// pbsSummaryTypes are the seven task types of PBS's Task Summary, in its order.
var pbsSummaryTypes = []string{
	"backup", "prune", "garbage_collection", "sync", "verify", "tape-backup", "tape-restore",
}

// pbsSummaryCount is one type's tasks by outcome.
type pbsSummaryCount struct {
	OK      int `json:"ok"`
	Warning int `json:"warning"`
	Error   int `json:"error"`
}

// pbsLongTask is one of the longest tasks: PBS's task and its duration in
// seconds (0 while it runs, as PBS's proxmox-tasks model has it).
type pbsLongTask struct {
	proxmox.PBSTask
	Duration int64 `json:"duration"`
}

// pbsTaskSummary is what GET …/task-summary answers.
type pbsTaskSummary struct {
	Days int `json:"days"`
	// Since is the window's start, Unix seconds: what a count's link filters by.
	Since     int64                      `json:"since"`
	Counts    map[string]pbsSummaryCount `json:"counts"`
	Longest   []pbsLongTask              `json:"longest"`
	Truncated bool                       `json:"truncated"`
}

// pbsSummaryType maps a task's worker type to the Task Summary's type as PBS's
// Dashboard does (Dashboard.js updateTasks): syncjob is sync, verif* is verify,
// prune* is prune, tape-backup* is tape-backup. Anything else keeps its name,
// and one outside the seven is not counted.
func pbsSummaryType(workerType string) string {
	switch {
	case workerType == "syncjob":
		return "sync"
	case strings.HasPrefix(workerType, "verif"):
		return "verify"
	case strings.HasPrefix(workerType, "prune"):
		return "prune"
	case strings.HasPrefix(workerType, "tape-backup"):
		return "tape-backup"
	}
	return workerType
}

// pbsSummaryOutcome is PBS's parse_task_status: OK is ok, WARNINGS: … is
// warning, unknown is left out, and anything else is an error.
func pbsSummaryOutcome(status string) string {
	switch {
	case status == "OK":
		return "ok"
	case status == "unknown":
		return ""
	case strings.HasPrefix(status, "WARNINGS: "):
		return "warning"
	}
	return "error"
}

// summarizeTasks counts tasks by type and outcome and picks the longest ones,
// as PBS's Dashboard does. A task without a status is still running and is not
// counted; one without an end has duration 0.
func summarizeTasks(tasks []proxmox.PBSTask) (map[string]pbsSummaryCount, []pbsLongTask) {
	counts := make(map[string]pbsSummaryCount, len(pbsSummaryTypes))
	for _, typ := range pbsSummaryTypes {
		counts[typ] = pbsSummaryCount{}
	}
	long := make([]pbsLongTask, 0, len(tasks))
	for _, task := range tasks {
		var duration int64
		if task.EndTime > 0 {
			duration = task.EndTime - task.StartTime
		}
		long = append(long, pbsLongTask{PBSTask: task, Duration: duration})

		typ := pbsSummaryType(task.Type)
		count, counted := counts[typ]
		if !counted || task.Status == "" {
			continue
		}
		switch pbsSummaryOutcome(task.Status) {
		case "ok":
			count.OK++
		case "warning":
			count.Warning++
		case "error":
			count.Error++
		}
		counts[typ] = count
	}
	sort.SliceStable(long, func(i, j int) bool {
		if long[i].Duration != long[j].Duration {
			return long[i].Duration > long[j].Duration
		}
		return long[i].UPID < long[j].UPID
	})
	if len(long) > pbsLongestTasks {
		long = long[:pbsLongestTasks]
	}
	return counts, long
}

// GetPBSTaskSummary handles GET /api/v1/pbs-servers/:pbs_id/task-summary: the
// counts of PBS's Dashboard Task Summary and its Longest Tasks over the last
// days days. It reads the server's tasks since then in pages and gives up past
// pbsSummaryPage*pbsSummaryMaxPages of them, saying so (truncated). The gate is
// the task list's own, view:backup.
func (h *BackupHandler) GetPBSTaskSummary(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	if _, err := h.requirePBSPerm(c, pbsID, "view"); err != nil {
		return err
	}
	days := int(p.Int("days"))
	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}
	since := time.Now().Add(-time.Duration(days) * 24 * time.Hour).Unix()
	var tasks []proxmox.PBSTask
	truncated := false
	for page := range pbsSummaryMaxPages {
		// Each page has its own budget: up to 20 reads of 5,000 rows are not one
		// read. A budget that runs out after some pages ends the summary there,
		// marked truncated, rather than failing it.
		rows, err := h.readTaskSummaryPage(c, client, page, since)
		if err != nil {
			if page > 0 && errors.Is(err, context.DeadlineExceeded) {
				truncated = true
				break
			}
			if errors.Is(err, context.DeadlineExceeded) {
				// The first page: the client's own answer, as before.
				err = proxmox.ErrConnectionFailed
			}
			return mapPBSHostError(err, "tasks")
		}
		tasks = append(tasks, rows...)
		if len(rows) < pbsSummaryPage {
			break
		}
		truncated = page == pbsSummaryMaxPages-1
	}
	counts, longest := summarizeTasks(tasks)
	for i := range longest {
		longest[i].Status = redact.Text(longest[i].Status)
	}
	return c.JSON(pbsTaskSummary{Days: days, Since: since, Counts: counts, Longest: longest, Truncated: truncated})
}

// readTaskSummaryPage reads one page of the server's tasks since, within its own read budget.
func (h *BackupHandler) readTaskSummaryPage(c fiber.Ctx, client *proxmox.PBSClient, page int, since int64) ([]proxmox.PBSTask, error) {
	ctx, cancel := h.readContext(c)
	defer cancel()
	rows, _, err := client.GetTasks(ctx, proxmox.PBSTaskQuery{
		Start: page * pbsSummaryPage, Limit: pbsSummaryPage, Since: &since,
	})
	if err != nil && ctx.Err() != nil {
		// The client words a timeout as a lost connection; the budget is what ran out.
		return nil, ctx.Err()
	}
	return rows, err
}
