package deploy

import (
	"context"
	"errors"
	"fmt"
	"ld_server/model"
	"ld_server/service/notify"
	"log/slog"
	"os"
	"strings"
	"sync"
	"time"
)

type ReleaseOptions struct {
	PrepareConcurrency int
	DeployConcurrency  int
	Comment            string
	UseFastMode        bool
	SendWecomNotify    bool
	IncludeAgentLogs   bool
}

var activeReleases sync.Map

var ErrHistorySave = errors.New("部署已执行，保存部署历史失败")

// AcquireRelease prevents the Web API and MCP from publishing the same service concurrently.
func AcquireRelease(serviceID int) (release func(), err error) {
	if _, loaded := activeReleases.LoadOrStore(serviceID, struct{}{}); loaded {
		return nil, fmt.Errorf("该服务正在部署，请稍后再试")
	}
	return func() { activeReleases.Delete(serviceID) }, nil
}

// RunRelease executes a validated release. The caller holds its release lock.
func RunRelease(ctx context.Context, service *model.DeployService, targets []model.DeployTarget, options ReleaseOptions, send func(string)) error {
	start := time.Now()
	deployErr := deployRelease(ctx, service, targets, options, send)
	send(fmt.Sprintf("部署阶段总耗时 %s（%d 个目标）", elapsed(start), len(targets)))
	if options.SendWecomNotify {
		hosts := make([]string, 0, len(targets))
		for _, target := range targets {
			hosts = append(hosts, fmt.Sprintf("%s:%d", target.Host, target.Port))
		}
		info := notify.DeployNotifyInfo{
			WebhookKey:   service.WecomWebhookKey,
			Environment:  service.Environment,
			GroupName:    service.GroupName,
			ServiceName:  service.ServiceName,
			Hosts:        hosts,
			Success:      deployErr == nil,
			Comment:      strings.Clone(options.Comment),
			MentionUsers: service.WecomNotifyUsers,
		}
		if strings.TrimSpace(info.WebhookKey) == "" {
			send("未配置企业微信机器人Key，跳过通知")
		} else if strings.ContainsAny(info.WebhookKey, "\r\n\t") {
			send("企业微信通知发送失败，请检查机器人配置")
		} else {
			select {
			case notificationQueue <- info:
				send("企业微信通知已排队")
			default:
				send("企业微信通知队列已满，未发送")
			}
		}

	}
	if deployErr != nil {
		send("部署失败: " + deployErr.Error())
		return deployErr
	}
	if err := saveDeployHistory(ctx, service.Id, options.Comment); err != nil {
		result := fmt.Errorf("%w: %v", ErrHistorySave, err)
		send(result.Error())
		return result
	}
	send("部署成功")
	return nil
}

func deployRelease(ctx context.Context, service *model.DeployService, targets []model.DeployTarget, options ReleaseOptions, send func(string)) error {
	if options.PrepareConcurrency < 0 || options.PrepareConcurrency > 16 || options.DeployConcurrency < 0 || options.DeployConcurrency > 16 {
		return errors.New("并发数必须为 1 至 16，0 使用默认配置")
	}
	var mu sync.Mutex
	output := send
	send = func(text string) { mu.Lock(); defer mu.Unlock(); output(text) }
	if options.UseFastMode {
		send("开始快速模式部署")
		start := time.Now()
		source, err := NewFastDeploySource(service.ProjectPath, service.IgnoreFileRegex, send)
		if err != nil {
			return err
		}
		send(fmt.Sprintf("扫描源文件 %d 个，耗时 %s", len(source.fileInfos), elapsed(start)))
		return runPlans(ctx, service, targets, options, source, "", send)
	}
	tempDir, path, err := PrepareDeployPackage(service, send)
	if err != nil {
		return err
	}
	defer os.RemoveAll(tempDir)
	return runPlans(ctx, service, targets, options, nil, path, send)
}

var notificationQueue = make(chan notify.DeployNotifyInfo, 64)

func init() {
	go func() {
		for info := range notificationQueue {
			_ = notify.SendDeployNotification(info, func(msg string) { slog.Info(msg) })
		}
	}()
}

func elapsed(start time.Time) time.Duration { return time.Since(start).Round(time.Microsecond) }
