package deploy

import (
	"context"
	"fmt"
	"ld_server/model"
	"net/http"
	"time"
)

const targetHealthTimeout = 60 * time.Second

func checkTargetHealth(ctx context.Context, target model.DeployTarget, send func(string)) error {
	if target.HealthCheckURL == "" {
		return nil
	}
	start := time.Now()
	defer func() { send(fmt.Sprintf("%s 健康检查耗时 %s", target.Host, elapsed(start))) }()
	checkCtx, cancel := context.WithTimeout(ctx, targetHealthTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(checkCtx, http.MethodGet, target.HealthCheckURL, nil)
	if err != nil {
		return fmt.Errorf("目标 %s:%d 的健康检查 URL 无效", target.Host, target.Port)
	}
	client := &http.Client{
		Timeout: 5 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	send(fmt.Sprintf("开始检查目标 %s:%d 的健康状态（最多等待 60 秒）", target.Host, target.Port))

	var lastResult string
	for checkCtx.Err() == nil {
		resp, err := client.Do(req.Clone(checkCtx))
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK && checkCtx.Err() == nil {
				send(fmt.Sprintf("目标 %s:%d 健康检查通过 (HTTP 200)", target.Host, target.Port))
				return nil
			}
			lastResult = fmt.Sprintf("HTTP %d", resp.StatusCode)
		} else if checkCtx.Err() == nil {
			lastResult = "请求失败"
		}

		interval := time.Second
		if time.Since(start) < 2*time.Second {
			interval = 250 * time.Millisecond
		}
		timer := time.NewTimer(interval)
		select {
		case <-timer.C:
		case <-checkCtx.Done():
		}
		timer.Stop()
	}
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("目标 %s:%d 的健康检查已中断: %w", target.Host, target.Port, err)
	}
	if lastResult == "" {
		lastResult = "未收到响应"
	}
	return fmt.Errorf("目标 %s:%d 的健康检查超时（60 秒内未返回 HTTP 200，最后结果：%s）: %w", target.Host, target.Port, lastResult, checkCtx.Err())
}
