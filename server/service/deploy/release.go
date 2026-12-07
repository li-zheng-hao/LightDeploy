package deploy

import (
	"context"
	"errors"
	"fmt"
	"ld_server/model"
	"ld_server/service/notify"
	"os"
	"sync"
)

type ReleaseOptions struct {
	Comment          string
	UseFastMode      bool
	SendWecomNotify  bool
	IncludeAgentLogs bool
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
	deployErr := deployRelease(ctx, service, targets, options, send)
	if options.SendWecomNotify {
		hosts := make([]string, 0, len(targets))
		for _, target := range targets {
			hosts = append(hosts, fmt.Sprintf("%s:%d", target.Host, target.Port))
		}
		_ = notify.SendDeployNotification(notify.DeployNotifyInfo{
			WebhookKey:   service.WecomWebhookKey,
			Environment:  service.Environment,
			GroupName:    service.GroupName,
			ServiceName:  service.ServiceName,
			Hosts:        hosts,
			Success:      deployErr == nil,
			Comment:      options.Comment,
			MentionUsers: service.WecomNotifyUsers,
		}, send)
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
	if options.UseFastMode {
		send("开始快速模式部署")
		source, err := NewFastDeploySource(service.ProjectPath, service.IgnoreFileRegex, send)
		if err != nil {
			return err
		}
		for _, target := range targets {
			send(fmt.Sprintf("开始处理目标机器: %s", target.Host))
			if err := ctx.Err(); err != nil {
				return err
			}
			if err := source.deployToTarget(ctx, &target, service, options.IncludeAgentLogs); err != nil {
				return err
			}
			if err := checkTargetHealth(ctx, target, send); err != nil {
				return err
			}
		}
		return nil
	}

	tempDir, zipFilePath, err := PrepareDeployPackage(service, send)
	if err != nil {
		return err
	}
	defer os.RemoveAll(tempDir)
	for _, target := range targets {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := deployToTarget(ctx, target, service, zipFilePath, options.IncludeAgentLogs, send); err != nil {
			return err
		}
		if err := checkTargetHealth(ctx, target, send); err != nil {
			return err
		}
	}
	return nil
}
