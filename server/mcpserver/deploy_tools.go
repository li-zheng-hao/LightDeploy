package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"ld_server/service/deploy"
	"ld_shared/sse"
	"log/slog"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type deployInput struct {
	ServiceID       int    `json:"serviceId" jsonschema:"LightDeploy service ID"`
	TargetIDs       []int  `json:"targetIds" jsonschema:"Explicit list of target IDs that belong to the service"`
	Confirm         bool   `json:"confirm" jsonschema:"Set to true only after the user has explicitly confirmed this release and its targets"`
	Comment         string `json:"comment,omitempty" jsonschema:"Release note, up to 1000 characters"`
	SendWecomNotify *bool  `json:"sendWecomNotify,omitempty" jsonschema:"Send a WeCom notification when a webhook is configured; defaults to true"`
}

type taskInput struct {
	TaskID string `json:"taskId" jsonschema:"Task ID returned by deploy_service"`
	After  uint64 `json:"after,omitempty" jsonschema:"Return log events with IDs greater than this cursor"`
}

type taskAccepted struct {
	TaskID string `json:"taskId"`
	Status string `json:"status"`
}

type taskView struct {
	TaskID    string         `json:"taskId"`
	Status    string         `json:"status"`
	Events    []sse.LogEvent `json:"events"`
	NextAfter uint64         `json:"nextAfter"`
	HasMore   bool           `json:"hasMore"`
	Truncated bool           `json:"truncated"`
}

func registerDeployTools(server *mcp.Server) {
	// Keep authenticated task logs separate from the Web interface's SSE broadcast.
	logs := sse.NewTaskLogs(100, 256, time.Hour)
	workers := make(chan struct{}, 2)
	addTool(server, "deploy_service", "Publish changed files from the configured build output to the selected targets. Ask the user to confirm the exact service and targets first. Returns a task ID; use get_deploy_task for the outcome.", false,
		func(_ context.Context, in deployInput) (taskAccepted, error) {
			return startDeploy(logs, workers, in)
		})
	addTool(server, "get_deploy_task", "Get an MCP deployment task's status and logs. Pass nextAfter back as after to continue reading.", true,
		func(_ context.Context, in taskInput) (taskView, error) {
			if _, err := uuid.Parse(in.TaskID); err != nil {
				return taskView{}, fmt.Errorf("taskId 无效")
			}
			snapshot, err := logs.Snapshot(in.TaskID, in.After)
			if err != nil {
				return taskView{}, fmt.Errorf("MCP 部署任务不存在或日志已过期")
			}
			result := taskView{TaskID: in.TaskID, Status: "running", Events: snapshot.Events, NextAfter: in.After, Truncated: snapshot.Truncated}
			if snapshot.Finished {
				result.Status = snapshot.Result
			}
			const pageSize = 20
			if len(result.Events) > pageSize {
				result.Events = result.Events[:pageSize]
				result.HasMore = true
			}
			if len(result.Events) > 0 {
				result.NextAfter = result.Events[len(result.Events)-1].ID
			}
			return result, nil
		})
}

func startDeploy(logs *sse.TaskLogs, workers chan struct{}, in deployInput) (taskAccepted, error) {
	if !in.Confirm {
		return taskAccepted{}, fmt.Errorf("请先确认服务和目标，再传入 confirm: true")
	}
	if in.ServiceID <= 0 || len(in.TargetIDs) == 0 || len(in.TargetIDs) > 100 {
		return taskAccepted{}, fmt.Errorf("serviceId 必须为正整数，targetIds 必须包含 1 到 100 个目标")
	}
	if utf8.RuneCountInString(in.Comment) > 1000 {
		return taskAccepted{}, fmt.Errorf("comment 不能超过 1000 个字符")
	}
	seen := make(map[int]bool, len(in.TargetIDs))
	for _, id := range in.TargetIDs {
		if id <= 0 || seen[id] {
			return taskAccepted{}, fmt.Errorf("targetIds 必须为互不重复的正整数")
		}
		seen[id] = true
	}
	service, targets, err := deploy.ValidateDeployRequest(in.ServiceID, in.TargetIDs)
	if err != nil || len(*targets) != len(in.TargetIDs) {
		return taskAccepted{}, fmt.Errorf("服务或目标不存在，或目标不属于所选服务")
	}
	release, err := deploy.AcquireRelease(service.Id)
	if err != nil {
		return taskAccepted{}, err
	}
	select {
	case workers <- struct{}{}:
	default:
		release()
		return taskAccepted{}, fmt.Errorf("同时运行的 MCP 部署已达上限，请稍后再试")
	}
	taskID := uuid.NewString()
	if err := logs.Start(taskID); err != nil {
		<-workers
		release()
		return taskAccepted{}, err
	}
	// The release continues after the initiating MCP request has returned.
	go func() {
		status := "failed"
		defer func() {
			if v := recover(); v != nil {
				slog.Error("MCP 部署异常退出", "taskId", taskID, "panic", v)
				logs.Send(taskID, "部署异常退出，请检查服务端日志")
			}
			release()
			<-workers
			logs.FinishWithResult(taskID, status)
		}()
		send := func(message string) {
			const maxRunes = 1000
			if utf8.RuneCountInString(message) > maxRunes {
				message = string([]rune(message)[:maxRunes]) + "…"
			}
			logs.Send(taskID, message)
			slog.Info("MCP 部署日志", "taskId", taskID, "message", message)
		}
		send(fmt.Sprintf("开始部署服务 %d 到目标 %v", in.ServiceID, in.TargetIDs))
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
		defer cancel()
		err := deploy.RunRelease(ctx, service, *targets, deploy.ReleaseOptions{
			Comment:         strings.TrimSpace(in.Comment),
			UseFastMode:     true,
			SendWecomNotify: in.SendWecomNotify == nil || *in.SendWecomNotify,
		}, send)
		switch {
		case err == nil:
			status = "succeeded"
		case errors.Is(err, deploy.ErrHistorySave):
			status = "history_failed"
		}
	}()
	return taskAccepted{TaskID: taskID, Status: "running"}, nil
}
