package deploy

import (
	archivezip "archive/zip"
	"context"
	"errors"
	"fmt"
	"ld_agent/internal/service"
	"ld_shared/error_response"
	"ld_shared/sse"
	"ld_shared/zip"
	"log/slog"
	"mime/multipart"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
)

const deploymentStepTimeout = 60 * time.Second

type DeployWindowsServiceRequest struct {
	ServiceName  string                `form:"serviceName"`
	ServicePath  string                `form:"servicePath"`
	ExePath      string                `form:"exePath"`
	ZipFile      *multipart.FileHeader `form:"file"`
	OnlyCopyFile bool                  `form:"onlyCopyFile"`
}

// DeployWindowsService 部署服务（Windows/Linux 通用）
func DeployWindowsService(c *fiber.Ctx) error {
	slog.Info("开始部署服务")
	var request DeployWindowsServiceRequest
	if err := c.BodyParser(&request); err != nil {
		slog.Error("请求参数绑定失败", "error", err)
		return error_response.NewErrorResponse(c, err.Error())
	}

	file, err := c.FormFile("file")
	if err != nil {
		slog.Error("未上传zip文件")
		return error_response.NewErrorResponse(c, "请上传zip文件")
	}
	request.ZipFile = file

	slog.Info("验证请求参数",
		"serviceName", request.ServiceName,
		"servicePath", request.ServicePath,
		"exePath", request.ExePath,
		"fileName", request.ZipFile.Filename,
		"onlyCopyFile", request.OnlyCopyFile)

	if request.ServiceName == "" {
		return error_response.NewErrorResponse(c, "请输入服务名称")
	}
	if request.ServicePath == "" {
		return error_response.NewErrorResponse(c, "请输入服务路径")
	}
	if !strings.HasSuffix(request.ZipFile.Filename, ".zip") {
		return error_response.NewErrorResponse(c, "请上传zip文件")
	}
	archive, err := request.ZipFile.Open()
	if err != nil {
		return error_response.NewErrorResponse(c, "打开压缩包失败: "+err.Error())
	}
	defer archive.Close()
	if _, err := archivezip.NewReader(archive, request.ZipFile.Size); err != nil {
		return error_response.NewErrorResponse(c, "压缩包无效: "+err.Error())
	}

	manager := service.NewManager()
	var timings []string
	record := func(stage string, started time.Time) {
		timings = append(timings, fmt.Sprintf("%s;dur=%.2f", stage, time.Since(started).Seconds()*1000))
		c.Set("Server-Timing", strings.Join(timings, ", "))
	}

	if !request.OnlyCopyFile {
		slog.Info("等待服务停止", "serviceName", request.ServiceName)
		sse.SendMessage("等待服务停止: " + request.ServiceName)
		ctx, cancel := context.WithTimeout(c.UserContext(), deploymentStepTimeout)
		started := time.Now()
		err := manager.StopAndWait(ctx, request.ServiceName)
		record("stop", started)
		cancel()
		if err != nil {
			slog.Error("停止服务失败", "error", err)
			message := "停止服务失败: " + err.Error()
			if errors.Is(err, context.DeadlineExceeded) {
				message = fmt.Sprintf("停止服务超时（%s）: %s", deploymentStepTimeout, request.ServiceName)
			}
			sse.SendMessage(message)
			return error_response.NewErrorResponse(c, message)
		}
		slog.Info("服务已停止", "serviceName", request.ServiceName)
	}

	slog.Info("开始解压文件", "targetPath", request.ServicePath)
	unzipStart := time.Now()
	err = retryDeploymentStep("解压文件", deploymentStepTimeout, 3*time.Second, func() error {
		return zip.UncompressZipReader(archive, request.ZipFile.Size, request.ServicePath)
	})
	record("unzip", unzipStart)
	if err != nil {
		slog.Error("解压文件最终失败", "error", err)
		sse.SendMessage("解压文件最终失败: " + err.Error())
		return error_response.NewErrorResponse(c, err.Error())
	}
	slog.Info("文件解压成功")
	sse.SendMessage("文件解压成功")

	// Linux 下 zip 不保留可执行权限，需要重新赋予
	if request.ExePath != "" {
		if err := service.EnsureExecutable(request.ExePath); err != nil {
			slog.Warn("设置可执行权限失败", "exePath", request.ExePath, "error", err)
		}
	}

	if !request.OnlyCopyFile {
		slog.Info("准备启动服务", "serviceName", request.ServiceName)
		start := time.Now()
		err := retryDeploymentStep("启动服务", deploymentStepTimeout, 2*time.Second, func() error {
			return manager.Start(request.ServiceName)
		})
		record("start", start)
		if err != nil {
			slog.Error("启动服务最终失败", "error", err)
			sse.SendMessage("启动服务最终失败: " + err.Error())
			return error_response.NewErrorResponse(c, err.Error())
		}
		slog.Info("服务已启动", "serviceName", request.ServiceName)
	}

	slog.Info("部署完成")
	return c.JSON(nil)
}

// retryDeploymentStep 用截止时间限制重试，在当前操作返回后再决定是否重试。
func retryDeploymentStep(step string, timeout, interval time.Duration, run func() error) error {
	deadline := time.Now().Add(timeout)
	err := run()
	if err == nil {
		return nil
	}

	for attempt := 1; ; attempt++ {
		remaining := time.Until(deadline)
		if remaining <= 0 {
			break
		}
		time.Sleep(min(interval, remaining))
		if !time.Now().Before(deadline) {
			break
		}
		slog.Warn(step+"失败，准备重试", "retry", attempt, "error", err)
		sse.SendMessage(fmt.Sprintf("%s失败，第%d次重试: %v", step, attempt, err))
		if !time.Now().Before(deadline) {
			break
		}
		if err = run(); err == nil {
			return nil
		}
	}
	return fmt.Errorf("%s重试超时（%s）: %w", step, timeout, err)
}
