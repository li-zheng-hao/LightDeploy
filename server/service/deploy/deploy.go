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
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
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
	executablePath, err := os.Executable()
	if err != nil {
		return "", "", fmt.Errorf("获取当前程序路径失败: %v", err)
	}

	tempDir := filepath.Join(filepath.Dir(executablePath), "ld_deploy_temp", uuid.New().String())
	if err := os.MkdirAll(tempDir, 0755); err != nil {
		return "", "", fmt.Errorf("创建临时目录失败: %v", err)
	}

	zipFilePath := filepath.Join(tempDir, "deploy.zip")

	sendMessage("开始压缩文件")
	// 先过滤文件再压缩
	filteredDir, err := prepareFilteredDirectory(service.ProjectPath, service.IgnoreFileRegex, tempDir)
	if err != nil {
		os.RemoveAll(tempDir)
		return "", "", fmt.Errorf("准备过滤目录失败: %v", err)
	}
	defer os.RemoveAll(filteredDir)

	if err := zip.CompressFolderWithLevel(filteredDir, zipFilePath, 3); err != nil {
		os.RemoveAll(tempDir)
		return "", "", fmt.Errorf("压缩部署包失败: %w", err)
	}
	sendMessage("压缩完成")

	if fileInfo, err := os.Stat(zipFilePath); err == nil {
		sizeMB := float64(fileInfo.Size()) / 1024 / 1024
		sendMessage(fmt.Sprintf("压缩包大小: %.4f MB", sizeMB))
	}

	return tempDir, zipFilePath, nil
}

func prepareFilteredDirectory(projectPath string, ignoreFileRegex string, tempDir string) (string, error) {
	var re *regexp.Regexp
	var err error
	// 当 ignoreFileRegex 为空时，不进行正则编译与匹配
	if strings.TrimSpace(ignoreFileRegex) != "" {
		re, err = regexp.Compile(ignoreFileRegex)
		if err != nil {
			return "", fmt.Errorf("编译正则表达式失败: %v", err)
		}
	}

	filteredDir := filepath.Join(tempDir, "filtered")
	// 确保过滤目录是干净的
	if _, statErr := os.Stat(filteredDir); statErr == nil {
		if rmErr := os.RemoveAll(filteredDir); rmErr != nil {
			return "", fmt.Errorf("清理过滤目录失败: %v", rmErr)
		}
	}
	if err := os.MkdirAll(filteredDir, 0755); err != nil {
		return "", fmt.Errorf("创建过滤目录失败: %v", err)
	}

	err = filepath.Walk(projectPath, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		// 跳过自身生成的过滤目录，避免递归复制
		if info.IsDir() {
			if path == filteredDir {
				return filepath.SkipDir
			}
			return nil
		}

		if !info.IsDir() {
			relPath, err := filepath.Rel(projectPath, path)
			if err != nil {
				return err
			}
			if re != nil && re.MatchString(relPath) {
				return nil
			}
			// 复制文件到过滤目录中保持相对路径
			dstPath := filepath.Join(filteredDir, relPath)
			if mkErr := os.MkdirAll(filepath.Dir(dstPath), 0755); mkErr != nil {
				return mkErr
			}
			if cpErr := copyFile(path, dstPath); cpErr != nil {
				return cpErr
			}
		}
		return nil
	})

	return filteredDir, err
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
		Timeout: time.Minute * 5,
	}
	resp, err := client.Get(fmt.Sprintf("http://%s:%d/api/sse/sse", host, port))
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

	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	part, err := writer.CreateFormFile("file", "deploy.zip")
	if err != nil {
		return fmt.Errorf("创建表单失败: %v", err)
	}

	_, err = io.Copy(part, file)
	if err != nil {
		return fmt.Errorf("复制文件失败: %v", err)
	}

	writer.WriteField("serviceName", service.ServiceName)
	writer.WriteField("servicePath", target.ServicePath)
	writer.WriteField("exePath", target.ExePath)
	writer.WriteField("onlyCopyFile", fmt.Sprintf("%v", service.OnlyCopyFile))
	writer.Close()

	req.Body = io.NopCloser(body)
	req.Header.Set("Content-Type", writer.FormDataContentType())

	if !service.OnlyCopyFile && target.ServiceEnvironment != nil && target.OsType != model.OsTypeLinux {
		msg, err := SyncEnvironment(ctx, target, service.ServiceName, false)
		if err != nil {
			return err
		}
		sendMessage(target.Host + " 服务环境变量: " + msg)
	}
	client := &http.Client{Timeout: agentUploadTimeout}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("部署请求中断，目标结果未知，请核对目标状态后再决定是否重试: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		bodyBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("部署失败，状态码：%d，错误：%s", resp.StatusCode, string(bodyBytes))
	}

	sendMessage("部署完成:" + target.Host)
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

// PrepareUpdateFiles 准备需要更新的文件
func PrepareUpdateFiles(sourceDir string, compareResult *dto.CompareFilesResponse) (string, error) {
	if len(compareResult.FileInfos) == 0 {
		return "", nil
	}

	// 创建新的临时目录
	executablePath, err := os.Executable()
	if err != nil {
		return "", err
	}
	newTempDir := filepath.Join(filepath.Dir(executablePath), "ld_deploy_temp", fmt.Sprintf("filtered_%s", uuid.New().String()))
	if err := os.MkdirAll(newTempDir, 0755); err != nil {
		return "", err
	}

	// 复制需要更新的文件
	for _, file := range compareResult.FileInfos {
		srcPath := filepath.Join(sourceDir, file.FileRelativePath)
		dstPath := filepath.Join(newTempDir, file.FileRelativePath)

		if err := os.MkdirAll(filepath.Dir(dstPath), 0755); err != nil {
			return "", err
		}

		if err := copyFile(srcPath, dstPath); err != nil {
			return "", err
		}
	}

	return newTempDir, nil
}

// DeployToTarget 快速部署到目标机器，复用本次发布的源文件清单和哈希缓存。
func (source *FastDeploySource) DeployToTarget(target *model.DeployTarget, deployService *model.DeployService) error {
	return source.deployToTarget(context.Background(), target, deployService, true)
}

func (source *FastDeploySource) deployToTarget(ctx context.Context, target *model.DeployTarget, deployService *model.DeployService, agentLogs bool) error {
	// 比较文件
	compareResult, err := source.compareWithTarget(ctx, *target)
	if err != nil {
		return fmt.Errorf("比较文件失败: %v", err)
	}

	if len(compareResult.FileInfos) == 0 {
		source.sendMessage(fmt.Sprintf("目标机器 %s 没有需要更新的文件", target.Host))
		if !deployService.OnlyCopyFile && target.ServiceEnvironment != nil && target.OsType != model.OsTypeLinux {
			msg, err := SyncEnvironment(ctx, *target, deployService.ServiceName, true)
			if err != nil {
				return err
			}
			source.sendMessage(target.Host + " 服务环境变量: " + msg)
		}
		return nil
	}

	// 准备更新文件
	filteredDir, err := PrepareUpdateFiles(source.sourceDir, compareResult)
	if err != nil {
		return fmt.Errorf("准备更新文件失败: %v", err)
	}
	if filteredDir == "" {
		return nil
	}
	defer os.RemoveAll(filteredDir)

	// 打包文件
	zipFilePath := filepath.Join(filepath.Dir(source.sourceDir), fmt.Sprintf("deploy_%s.zip", uuid.New().String()))
	if err := zip.CompressFolderWithLevel(filteredDir, zipFilePath, 3); err != nil {
		return fmt.Errorf("压缩文件失败: %v", err)
	}
	defer os.Remove(zipFilePath)
	fileNames := make([]string, 0, len(compareResult.FileInfos))
	for _, fileInfo := range compareResult.FileInfos {
		fileNames = append(fileNames, fileInfo.FileRelativePath)
	}
	source.sendMessage(fmt.Sprintf("目标机器 %s 需要更新 %d 个文件: %s", target.Host, len(compareResult.FileInfos), strings.Join(fileNames, ", ")))

	// 部署到目标机器
	if err := deployToTarget(ctx, *target, deployService, zipFilePath, agentLogs, source.sendMessage); err != nil {
		return fmt.Errorf("部署到目标机器 %s 失败: %v", target.Host, err)
	}

	return nil
}

func copyFile(src, dst string) error {
	// 读取源文件
	input, err := os.ReadFile(src)
	if err != nil {
		return err
	}

	// 写入目标文件
	if err := os.WriteFile(dst, input, 0644); err != nil {
		return err
	}

	// 获取源文件信息
	srcInfo, err := os.Stat(src)
	if err != nil {
		return err
	}

	// 设置目标文件修改时间
	return os.Chtimes(dst, srcInfo.ModTime(), srcInfo.ModTime())
}
