package deploy

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"ld_server/db"
	"ld_server/model"
	"ld_shared/dto"
	"ld_shared/sse"
	"ld_shared/zip"
	"mime/multipart"
	"net/http"
	"net/http/httptrace"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

const (
	operationTimeout    = 30 * time.Second
	agentCompareTimeout = 2 * time.Minute
	agentUploadTimeout  = 15 * time.Minute
)

// StartServiceOnTarget 在目标机器上启动服务
func StartServiceOnTarget(target *model.DeployTarget, service *model.DeployService) error {
	url := fmt.Sprintf("http://%s:%d/api/deploy/start-service?serviceName=%s",
		target.Host,
		target.Port,
		service.ServiceName,
	)

	// 使用重试机制调用agent接口
	var err error
	client := &http.Client{
		Timeout: operationTimeout,
	}

	req, err := http.NewRequest(http.MethodPost, url, nil)
	if err != nil {
		return fmt.Errorf("创建HTTP请求失败: %v", err)
	}

	resp, err := client.Do(req)
	if err == nil && resp.StatusCode == http.StatusOK {
		resp.Body.Close()
		return nil
	}
	if resp != nil {
		resp.Body.Close()
	}

	sse.SendMessage(fmt.Sprintf("启动服务失败: %v", err))
	return fmt.Errorf("启动服务失败: %v", err)
}

// StopServiceOnTarget 在目标机器上停止服务
func StopServiceOnTarget(target *model.DeployTarget, service *model.DeployService) error {
	url := fmt.Sprintf("http://%s:%d/api/deploy/stop-service?serviceName=%s",
		target.Host,
		target.Port,
		service.ServiceName,
	)

	// 使用重试机制调用agent接口
	var err error
	client := &http.Client{
		Timeout: operationTimeout,
	}

	req, err := http.NewRequest(http.MethodPost, url, nil)
	if err != nil {
		return fmt.Errorf("创建HTTP请求失败: %v", err)
	}

	resp, err := client.Do(req)
	if err == nil && resp.StatusCode == http.StatusOK {
		resp.Body.Close()
		return nil
	}
	if resp != nil {
		resp.Body.Close()
	}

	sse.SendMessage(fmt.Sprintf("停止服务失败: %v", err))
	return fmt.Errorf("停止服务失败: %v", err)
}

// ValidateDeployRequest 验证部署请求并获取服务和目标信息
func ValidateDeployRequest(serviceId int, targetIds []int) (*model.DeployService, *[]model.DeployTarget, error) {
	var service model.DeployService
	if err := db.DB.First(&service, serviceId).Error; err != nil {
		return nil, nil, fmt.Errorf("服务不存在")
	}

	var targets []model.DeployTarget
	if err := db.DB.Where("id IN ?", targetIds).Find(&targets).Error; err != nil {
		return nil, nil, fmt.Errorf("查询目标失败: %v", err)
	}
	if len(targets) == 0 {
		return nil, nil, fmt.Errorf("目标不存在")
	}

	for _, target := range targets {
		if target.ServiceId != service.Id {
			return nil, nil, fmt.Errorf("目标服务不匹配")
		}
	}

	return &service, &targets, nil
}

// PrepareDeployPackage 准备部署包
func PrepareDeployPackage(service *model.DeployService, senders ...func(string)) (string, string, error) {
	sendMessage := deployLogger(senders)
	started := time.Now()
	files, err := CollectSourceFileInfos(service.ProjectPath, service.IgnoreFileRegex)
	if err != nil {
		return "", "", err
	}
	sendMessage(fmt.Sprintf("扫描源文件 %d 个，耗时 %s", len(files), elapsed(started)))
	dir, err := os.MkdirTemp("", "ld-release-*")
	if err != nil {
		return "", "", err
	}
	path := filepath.Join(dir, "deploy.zip")
	if err := buildPackage(service.ProjectPath, path, files, sendMessage); err != nil {
		os.RemoveAll(dir)
		return "", "", err
	}
	return dir, path, nil
}

func buildPackage(root, path string, files []dto.CompareFileInfo, send func(string)) error {
	start := time.Now()
	if err := zip.CompressFiles(root, path, files, 3); err != nil {
		return fmt.Errorf("压缩部署包失败: %w", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	send(fmt.Sprintf("压缩完成：%d 个文件，%.2f MiB，耗时 %s", len(files), float64(info.Size())/(1<<20), elapsed(start)))
	return nil
}

// agentSSEConnection 用于管理agent SSE连接
type agentSSEConnection struct {
	done      chan struct{}
	body      io.ReadCloser
	closeOnce sync.Once
}

// connectToAgentSSE 连接到agent的SSE接口
func connectToAgentSSE(host string, port int, senders ...func(string)) (*agentSSEConnection, error) {
	sendMessage := deployLogger(senders)
	client := &http.Client{
		Timeout: time.Minute * 5, Transport: &http.Transport{ResponseHeaderTimeout: 2 * time.Second, DisableKeepAlives: true},
	}
	ctx, cancel := context.WithCancel(context.Background())
	timer := time.AfterFunc(2*time.Second, cancel)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("http://%s:%d/api/sse/sse", host, port), nil)
	if err != nil {
		timer.Stop()
		cancel()
		return nil, err
	}
	resp, err := client.Do(req)
	timer.Stop()
	if err != nil || resp.StatusCode != http.StatusOK {
		cancel()
	}
	if err != nil {
		return nil, fmt.Errorf("连接agent SSE失败: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("连接agent SSE失败，状态码: %d", resp.StatusCode)
	}
	conn := &agentSSEConnection{
		done: make(chan struct{}),
		body: resp.Body,
	}

	go func() {
		defer cancel()
		defer closeAgentSSE(conn)
		reader := bufio.NewReader(resp.Body)
		for {
			select {
			case <-conn.done:
				return
			default:
				line, err := reader.ReadString('\n')
				if err != nil {
					select {
					case <-conn.done:
						return
					default:
					}
					if err != io.EOF {
						sendMessage(fmt.Sprintf("agent SSE连接断开: %v", err))
					}
					return
				}
				if strings.HasPrefix(line, "data: ") {
					message := strings.TrimPrefix(line, "data: ")
					message = strings.TrimSpace(message)
					sendMessage("Agent消息:" + message)
				}
			}
		}
	}()

	return conn, nil
}

// closeAgentSSE 关闭agent SSE连接
func closeAgentSSE(conn *agentSSEConnection) {
	if conn != nil {
		conn.closeOnce.Do(func() {
			close(conn.done)
			conn.body.Close()
		})
	}
}

func deployToTarget(ctx context.Context, target model.DeployTarget, service *model.DeployService, zipFilePath string, agentLogs bool, sendMessage func(string)) error {
	sendMessage("开始部署到:" + target.Host)

	if agentLogs {
		conn, err := connectToAgentSSE(target.Host, target.Port, sendMessage)
		if err != nil {
			sendMessage(fmt.Sprintf("警告：无法连接到agent的SSE接口: %v", err))
		}
		defer closeAgentSSE(conn)
	}

	file, err := os.Open(zipFilePath)
	if err != nil {
		return fmt.Errorf("打开压缩文件失败: %v", err)
	}
	defer file.Close()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, fmt.Sprintf("http://%s:%d/api/deploy/deploy-windows-service", target.Host, target.Port), nil)
	if err != nil {
		return fmt.Errorf("创建HTTP请求失败: %v", err)
	}

	if err := setDeploymentBody(req, file, target, service); err != nil {
		return fmt.Errorf("准备部署表单失败: %w", err)
	}

	if !service.OnlyCopyFile && target.ServiceEnvironment != nil && target.OsType != model.OsTypeLinux {
		msg, err := SyncEnvironment(ctx, target, service.ServiceName, false)
		if err != nil {
			return err
		}
		sendMessage(target.Host + " 服务环境变量: " + msg)
	}
	client := &http.Client{Timeout: agentUploadTimeout}
	started := time.Now()
	written := make(chan time.Duration, 1)
	trace := &httptrace.ClientTrace{WroteRequest: func(info httptrace.WroteRequestInfo) {
		if info.Err == nil {
			select {
			case written <- elapsed(started):
			default:
			}
		}
	}}
	resp, err := client.Do(req.WithContext(httptrace.WithClientTrace(req.Context(), trace)))
	select {
	case duration := <-written:
		sendMessage(fmt.Sprintf("%s 上传请求写出耗时 %s", target.Host, duration))
	default:
	}
	sendMessage(fmt.Sprintf("%s 部署请求总耗时（含 Agent 执行）%s", target.Host, elapsed(started)))
	if err != nil {
		return fmt.Errorf("部署请求中断，目标结果未知，请核对目标状态后再决定是否重试: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		bodyBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("部署失败，状态码：%d，错误：%s", resp.StatusCode, string(bodyBytes))
	}

	if timings := resp.Header.Get("Server-Timing"); timings != "" {
		sendMessage(fmt.Sprintf("%s Agent 耗时（毫秒）: %s", target.Host, timings))
	}
	sendMessage("部署完成:" + target.Host)
	return nil
}

// 仅缓存 multipart 边界和字段；文件在发送时读取，保留明确长度以支持旧 Agent。
func setDeploymentBody(req *http.Request, file *os.File, target model.DeployTarget, service *model.DeployService) error {
	return SetUploadBody(req, file, [][2]string{{"serviceName", service.ServiceName}, {"servicePath", target.ServicePath}, {"exePath", target.ExePath}, {"onlyCopyFile", fmt.Sprint(service.OnlyCopyFile)}})
}
func SetUploadBody(req *http.Request, file *os.File, fields [][2]string) error {
	info, err := file.Stat()
	if err != nil {
		return err
	}
	var form bytes.Buffer
	writer := multipart.NewWriter(&form)
	if _, err := writer.CreateFormFile("file", "deploy.zip"); err != nil {
		return err
	}
	split := form.Len()
	for _, field := range fields {
		if err := writer.WriteField(field[0], field[1]); err != nil {
			return err
		}
	}
	if err := writer.Close(); err != nil {
		return err
	}
	data := form.Bytes()
	req.Body = io.NopCloser(io.MultiReader(bytes.NewReader(data[:split]), file, bytes.NewReader(data[split:])))
	req.ContentLength = int64(len(data)) + info.Size()
	req.Header.Set("Content-Type", writer.FormDataContentType())
	return nil
}

// saveDeployHistory 保存部署历史
func saveDeployHistory(ctx context.Context, serviceId int, comment string) error {
	history := &model.DeployHistory{
		ServiceId:  serviceId,
		DeployTime: time.Now(),
		Comment:    comment,
	}

	if err := db.DB.WithContext(ctx).Create(history).Error; err != nil {
		return fmt.Errorf("保存部署历史失败: %v", err)
	}
	return nil
}

// CollectSourceFileInfos 收集源目录下所有文件的信息
func CollectSourceFileInfos(sourceDir string, ignoreFileRegex string) ([]dto.CompareFileInfo, error) {
	var fileInfos []dto.CompareFileInfo
	var re *regexp.Regexp
	var err error

	// 如果正则表达式不为空，则编译正则表达式
	if ignoreFileRegex != "" {
		re, err = regexp.Compile(ignoreFileRegex)
		if err != nil {
			return nil, fmt.Errorf("编译正则表达式失败: %v", err)
		}
	}

	err = filepath.Walk(sourceDir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if !info.IsDir() {
			relPath, err := filepath.Rel(sourceDir, path)
			if err != nil {
				return err
			}

			// 如果正则表达式为空，则不进行匹配，直接添加文件
			matched := false
			if re != nil {
				matched = re.MatchString(relPath)
			}

			if !matched {
				fileInfos = append(fileInfos, dto.CompareFileInfo{
					FileRelativePath: relPath,
					FileSize:         info.Size(),
					ModifyTimeStamp:  info.ModTime().Unix(),
					ModifyTimeNano:   info.ModTime().UnixNano(),
				})
			}
		}
		return nil
	})
	return fileInfos, err
}

// CompareFilesWithTarget 与目标机器比较文件差异
func compareFilesWithTarget(ctx context.Context, target model.DeployTarget, fileInfos []dto.CompareFileInfo) (*dto.CompareFilesResponse, error) {
	compareRequest := dto.CompareFilesRequest{
		ServicePath:    target.ServicePath,
		FileInfos:      fileInfos,
		UseContentHash: true,
	}

	jsonData, err := json.Marshal(compareRequest)
	if err != nil {
		return nil, err
	}

	client := &http.Client{Timeout: agentCompareTimeout}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		fmt.Sprintf("http://%s:%d/api/deploy/compare-files", target.Host, target.Port),
		bytes.NewReader(jsonData))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, fmt.Errorf("compare files failed with status: %d: %s", resp.StatusCode, body)
	}

	var compareResult dto.CompareFilesResponse
	if err := json.NewDecoder(resp.Body).Decode(&compareResult); err != nil {
		return nil, err
	}

	return &compareResult, nil
}

// DeployToTarget 单目标调用的包只保留到本次调用结束。
func (source *FastDeploySource) DeployToTarget(target *model.DeployTarget, deployService *model.DeployService) error {
	return runPlans(context.Background(), deployService, []model.DeployTarget{*target}, ReleaseOptions{UseFastMode: true, IncludeAgentLogs: true}, source, "", source.sendMessage)
}
