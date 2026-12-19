package deploy

import (
	"context"
	"github.com/gofiber/fiber/v2"
	"ld_agent/internal/service"
	"ld_shared/dto"
	"ld_shared/error_response"
)

func UpdateEnvironment(c *fiber.Ctx) error {
	var req dto.EnvironmentRequest
	if c.BodyParser(&req) != nil || req.Environment == nil || req.ServiceName == "" {
		return error_response.NewErrorResponse(c, "服务环境变量参数无效")
	}
	entries, err := dto.ParseEnvironment(*req.Environment)
	if err != nil {
		return error_response.NewErrorResponse(c, err.Error())
	}
	manager := service.NewManager()
	needsRestart, err := service.ApplyEnvironment(req.ServiceName, entries)
	if err != nil {
		return error_response.NewErrorResponse(c, err.Error())
	}
	if req.Restart && req.RestartIfChanged && !needsRestart {
		return c.JSON(fiber.Map{"message": "配置未变化，已跳过重启"})
	}
	if req.Restart {
		running, err := manager.IsRunning(req.ServiceName)
		if err != nil {
			return error_response.NewErrorResponse(c, "配置已写入，查询服务状态失败")
		}
		if running {
			ctx, cancel := context.WithTimeout(c.UserContext(), deploymentStepTimeout)
			defer cancel()
			if manager.StopAndWait(ctx, req.ServiceName) != nil || manager.Start(req.ServiceName) != nil {
				return error_response.NewErrorResponse(c, "配置已写入，重启失败，请检查服务状态")
			}
			return c.JSON(fiber.Map{"message": "已更新并请求重启"})
		}
	}
	return c.JSON(fiber.Map{"message": "已更新，下次启动生效"})
}
