package target

import (
	"context"
	"encoding/json"
	"fmt"
	"ld_server/db"
	"ld_server/model"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// 收集所有目标机器的服务状态
type TargetStatus struct {
	TargetId int    `json:"targetId"`
	Status   string `json:"status"`
	Message  string `json:"message"`
}

func GetServiceStatus(serviceId int) ([]TargetStatus, error) {
	var service model.DeployService
	if err := db.DB.First(&service, serviceId).Error; err != nil {
		return nil, err
	}

	var targets []model.DeployTarget
	if err := db.DB.Where("service_id = ?", serviceId).Find(&targets).Error; err != nil {
		return nil, err
	}
	return QueryStatuses(context.Background(), service, targets), nil
}

// QueryStatuses returns statuses in target order, skipping runtime queries for copy-only services.
func QueryStatuses(ctx context.Context, service model.DeployService, targets []model.DeployTarget) []TargetStatus {
	statuses := make([]TargetStatus, len(targets))
	if service.OnlyCopyFile {
		for i, target := range targets {
			statuses[i] = TargetStatus{TargetId: target.Id, Status: "仅复制文件"}
		}
		return statuses
	}

	client := &http.Client{Timeout: 5 * time.Second}
	var wg sync.WaitGroup
	for i, target := range targets {
		wg.Add(1)
		go func() {
			defer wg.Done()
			statuses[i] = queryStatus(ctx, client, service.ServiceName, target)
		}()
	}
	wg.Wait()
	return statuses
}

func queryStatus(ctx context.Context, client *http.Client, serviceName string, target model.DeployTarget) TargetStatus {
	host := target.Host
	if strings.HasPrefix(host, "[") && strings.HasSuffix(host, "]") {
		host = host[1 : len(host)-1]
	}
	endpoint := url.URL{
		Scheme:   "http",
		Host:     net.JoinHostPort(host, strconv.Itoa(target.Port)),
		Path:     "/api/service/get-windows-service-status",
		RawQuery: url.Values{"serviceName": {serviceName}}.Encode(),
	}
	result := TargetStatus{TargetId: target.Id}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint.String(), nil)
	if err != nil {
		return TargetStatus{TargetId: target.Id, Status: "error", Message: "请求失败: " + err.Error()}
	}
	resp, err := client.Do(req)
	if err != nil {
		return TargetStatus{TargetId: target.Id, Status: "error", Message: "请求失败: " + err.Error()}
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return TargetStatus{TargetId: target.Id, Status: "error", Message: fmt.Sprintf("请求失败: HTTP %d", resp.StatusCode)}
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return TargetStatus{TargetId: target.Id, Status: "error", Message: "解析响应失败: " + err.Error()}
	}
	result.TargetId = target.Id
	return result
}
