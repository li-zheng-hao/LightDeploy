package deploy

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"ld_server/model"
	"ld_shared/dto"
	"net/http"
	"time"
)

func SyncEnvironment(ctx context.Context, target model.DeployTarget, name string, restart bool) (string, error) {
	return syncEnvironment(ctx, target, name, restart, false)
}

func syncEnvironment(ctx context.Context, target model.DeployTarget, name string, restart, onlyIfChanged bool) (string, error) {
	if target.OsType == model.OsTypeLinux || target.ServiceEnvironment == nil {
		return "未配置，已跳过", nil
	}
	data, err := json.Marshal(dto.EnvironmentRequest{ServiceName: name, Environment: target.ServiceEnvironment, Restart: restart, RestartIfChanged: onlyIfChanged})
	if err != nil {
		return "", err
	}
	url := fmt.Sprintf("http://%s:%d/api/deploy/update-environment", target.Host, target.Port)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(data))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	client := http.Client{Timeout: 90 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	var result struct {
		Message string `json:"message"`
	}
	if json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&result) != nil || result.Message == "" {
		return "", fmt.Errorf("Agent 返回异常 (%d)，请确认版本", resp.StatusCode)
	}
	if resp.StatusCode != 200 {
		return "", fmt.Errorf("更新环境变量失败: %s", result.Message)
	}
	return result.Message, nil
}
