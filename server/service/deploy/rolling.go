package deploy

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"ld_server/model"

	"net/http"
	"os"
	"strings"
	"sync"
	"time"
)

type targetPlan struct {
	target   model.DeployTarget
	path, id string
	staged   bool
}

func (p *targetPlan) url(action string) string {
	return fmt.Sprintf("http://%s:%d/api/deploy/%s", p.target.Host, p.target.Port, action)
}

// 准备阶段不写正式目录。所有目标准备完成后才按批次切换。
func runPlans(ctx context.Context, svc *model.DeployService, targets []model.DeployTarget, opt ReleaseOptions, source *FastDeploySource, full string, send func(string)) error {
	prep, batch := opt.PrepareConcurrency, opt.DeployConcurrency
	if prep == 0 {
		prep = 3
	}
	if batch == 0 {
		batch = 1
	}
	plans := make([]targetPlan, len(targets))
	for i, t := range targets {
		plans[i] = targetPlan{target: t, path: full}
	}
	var packages releasePackages
	defer packages.close()
	var packageMu sync.Mutex
	defer func() {
		_ = parallelPlans(context.Background(), plans, prep, func(p *targetPlan) error {
			if p.id != "" {
				if err := p.action(context.Background(), "cancel", nil, send); err != nil {
					send(fmt.Sprintf("%s 清理未切换的暂存包失败: %v", p.target.Host, err))
				}
			}
			return nil
		})
	}()
	send(fmt.Sprintf("准备并发 %d，滚动切换每批 %d 台", prep, batch))
	err := parallelPlans(ctx, plans, prep, func(p *targetPlan) error {
		if source != nil {
			started := time.Now()
			result, err := source.compareWithTarget(ctx, p.target)
			if err != nil {
				return err
			}
			send(fmt.Sprintf("%s 文件比较总耗时 %s", p.target.Host, elapsed(started)))
			changes := result.FileInfos
			p.staged = result.SupportsStaging
			if len(changes) == 0 {
				send(fmt.Sprintf("目标机器 %s 没有需要更新的文件", p.target.Host))
				return nil
			}
			packageMu.Lock()
			p.path, err = packages.get(source, changes)
			packageMu.Unlock()
			if err != nil {
				return err
			}
			var names []string
			for _, f := range changes[:min(len(changes), 20)] {
				names = append(names, f.FileRelativePath)
			}
			send(fmt.Sprintf("目标机器 %s 需要更新 %d 个文件: %s", p.target.Host, len(changes), strings.Join(names, ", ")))
		} else {
			var err error
			p.staged, err = p.supportsStaging(ctx)
			if err != nil {
				return err
			}
		}
		if !p.staged {
			send(p.target.Host + " 使用旧版部署接口，不支持自动回滚")
			return nil
		}
		return p.prepare(ctx, svc, send)
	})
	if err != nil {
		return err
	}
	for i := 0; i < len(plans); i += batch {
		group := plans[i:min(i+batch, len(plans))]
		err := parallelPlans(ctx, group, batch, func(p *targetPlan) error { return p.switchTarget(ctx, svc, opt, send) })
		if err != nil {
			return err
		}
	}
	return nil
}
func parallelPlans(ctx context.Context, plans []targetPlan, limit int, fn func(*targetPlan) error) error {
	var wg sync.WaitGroup
	var mu sync.Mutex
	var result error
	next := 0
	for range min(len(plans), limit) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				mu.Lock()
				if result != nil || next == len(plans) || ctx.Err() != nil {
					mu.Unlock()
					return
				}
				p := &plans[next]
				next++
				mu.Unlock()
				if err := fn(p); err != nil {
					mu.Lock()
					result = errors.Join(result, fmt.Errorf("%s:%d: %w", p.target.Host, p.target.Port, err))
					mu.Unlock()
					return
				}
			}
		}()
	}
	wg.Wait()
	return errors.Join(result, ctx.Err())
}
func (p *targetPlan) supportsStaging(ctx context.Context) (bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.url("capabilities"), nil)
	if err != nil {
		return false, err
	}
	resp, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == 404 || resp.StatusCode == 405 {
		return false, nil
	}
	if resp.StatusCode != 200 {
		return false, fmt.Errorf("查询 Agent 能力失败: %d", resp.StatusCode)
	}
	var result struct{ SupportsStaging bool }
	err = json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&result)
	return result.SupportsStaging, err
}
func (p *targetPlan) prepare(ctx context.Context, svc *model.DeployService, send func(string)) error {
	file, err := os.Open(p.path)
	if err != nil {
		return err
	}
	defer file.Close()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.url("prepare"), nil)
	if err != nil {
		return err
	}
	if err = setDeploymentBody(req, file, p.target, svc); err != nil {
		return err
	}
	start := time.Now()
	resp, err := (&http.Client{Timeout: agentUploadTimeout}).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return stageResponseError(resp, "prepare")
	}
	var result struct{ ID string }
	if err = json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&result); err != nil || result.ID == "" {
		return errors.New("Agent 未返回有效的暂存编号")
	}
	p.id = result.ID
	send(fmt.Sprintf("%s 上传及预解压耗时 %s，%s", p.target.Host, elapsed(start), resp.Header.Get("Server-Timing")))
	return nil
}
func stageResponseError(resp *http.Response, action string) error {
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	return fmt.Errorf("Agent %s 失败 (%d): %s", action, resp.StatusCode, body)
}
func (p *targetPlan) action(ctx context.Context, action string, env *string, send func(string)) error {
	data, err := json.Marshal(struct {
		ID          string  `json:"id"`
		Environment *string `json:"environment,omitempty"`
	}{p.id, env})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.url("stage/"+action), bytes.NewReader(data))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	timeout := 3 * time.Minute
	if action == "cancel" || action == "finish" {
		timeout = 15 * time.Second
	}
	resp, err := (&http.Client{Timeout: timeout}).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return stageResponseError(resp, action)
	}
	if timing := resp.Header.Get("Server-Timing"); timing != "" {
		send(fmt.Sprintf("%s Agent 耗时（毫秒）: %s", p.target.Host, timing))
	}
	return nil
}
func (p *targetPlan) switchTarget(ctx context.Context, svc *model.DeployService, opt ReleaseOptions, send func(string)) error {
	t := p.target
	var env *string
	if !svc.OnlyCopyFile && t.OsType != model.OsTypeLinux {
		env = t.ServiceEnvironment
	}
	if p.path == "" {
		if env != nil {
			msg, err := syncEnvironment(ctx, t, svc.ServiceName, true, true)
			if err != nil {
				return err
			}
			send(t.Host + " 服务环境变量: " + msg)
		}
		return checkTargetHealth(ctx, t, send)
	}
	if !p.staged {
		if err := deployToTarget(ctx, t, svc, p.path, opt.IncludeAgentLogs, send); err != nil {
			return err
		}
		return checkTargetHealth(ctx, t, send)
	}
	send("开始切换: " + t.Host)
	err := p.action(ctx, "activate", env, send)
	if err == nil {
		err = checkTargetHealth(ctx, t, send)
	}
	if err != nil {
		rollback := p.action(context.Background(), "rollback", nil, send)
		p.id = ""
		if rollback != nil {
			return errors.Join(err, fmt.Errorf("回滚未确认，请核对目标状态: %w", rollback))
		}
		send(t.Host + " 已回滚，停止后续批次")
		return err
	}
	err = p.action(context.Background(), "finish", nil, send)
	p.id = ""
	if err != nil {
		return fmt.Errorf("切换已完成，备份清理未确认: %w", err)
	}
	send("部署完成:" + t.Host)
	return nil
}
