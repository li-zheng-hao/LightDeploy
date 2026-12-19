package service

import (
	"fmt"
	"io"

	"net/http"
	"os"

	"time"

	"ld_server/service/deploy"
	"ld_shared/error_response"
	"ld_shared/sse"

	"github.com/gofiber/fiber/v2"
)

type InstallServiceRequest struct {
	ServiceId int   `json:"serviceId"`
	TargetIds []int `json:"targetIds"`
}

func InstallService(c *fiber.Ctx) error {
	var request InstallServiceRequest
	if err := c.BodyParser(&request); err != nil {
		return error_response.NewErrorResponse(c, err.Error())
	}

	// 验证服务和目标机器
	deployService, targets, err := deploy.ValidateDeployRequest(request.ServiceId, request.TargetIds)
	if err != nil {
		return error_response.NewErrorResponse(c, err.Error())
	}

	// 准备部署包
	tempDir, zipFilePath, err := deploy.PrepareDeployPackage(deployService)
	if err != nil {
		return error_response.NewErrorResponse(c, err.Error())
	}
	defer os.RemoveAll(tempDir)

	// 在所有目标机器上安装服务
	for _, target := range *targets {
		sse.SendMessage(fmt.Sprintf("正在机器 %s 上安装服务", target.Host))

		// 构建multipart请求
		file, err := os.Open(zipFilePath)
		if err != nil {
			return error_response.NewErrorResponse(c, fmt.Sprintf("打开文件失败: %v", err))
		}
		url := fmt.Sprintf("http://%s:%d/api/service/install-service", target.Host, target.Port)
		req, err := http.NewRequestWithContext(c.UserContext(), http.MethodPost, url, nil)
		if err == nil {
			err = deploy.SetUploadBody(req, file, [][2]string{{"serviceName", deployService.ServiceName}, {"exePath", target.ExePath}, {"servicePath", target.ServicePath}, {"exeParams", target.ExeParams}})
		}
		if err != nil {
			file.Close()
			return error_response.NewErrorResponse(c, err.Error())
		}
		client := &http.Client{
			Timeout: 5 * time.Minute,
		}
		resp, err := client.Do(req)
		file.Close()
		if err != nil {
			return error_response.NewErrorResponse(c, fmt.Sprintf("请求失败: %v", err))
		}

		if resp.StatusCode != http.StatusOK {
			bodyBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
			resp.Body.Close()
			return error_response.NewErrorResponse(c, fmt.Sprintf("安装服务失败: %s", string(bodyBytes)))
		}
		resp.Body.Close()
	}

	return c.JSON(fiber.Map{
		"message": "服务安装成功",
	})
}
