package deploy

import (
	"fmt"
	"github.com/gofiber/fiber/v2"
	"ld_server/model"
	"ld_server/service/deploy"
	"ld_shared/error_response"
	"log/slog"
)

func UpdateEnvironment(c *fiber.Ctx) error {
	var req struct {
		ServiceOperationRequest
		Restart bool `json:"restart"`
	}
	if c.BodyParser(&req) != nil {
		return error_response.NewErrorResponse(c, "无效请求")
	}
	svc, targets, err := deploy.ValidateDeployRequest(req.ServiceId, req.TargetIds)
	if err != nil {
		return error_response.NewErrorResponse(c, err.Error())
	}
	if len(*targets) != len(req.TargetIds) {
		return error_response.NewErrorResponse(c, "目标列表已变化")
	}
	for _, t := range *targets {
		if t.OsType == model.OsTypeLinux {
			return error_response.NewErrorResponse(c, "仅支持 Windows 目标")
		}
	}
	unlock, err := deploy.AcquireRelease(svc.Id)
	if err != nil {
		return error_response.NewErrorResponse(c, err.Error())
	}
	defer unlock()
	results := []string{}
	failed := false
	for _, t := range *targets {
		msg, err := deploy.SyncEnvironment(c.UserContext(), t, svc.ServiceName, req.Restart)
		if err != nil {
			msg = err.Error()
			failed = true
		}
		slog.Info("更新服务环境变量", "target", t.Id, "service", svc.Id, "restart", req.Restart, "success", err == nil)
		results = append(results, fmt.Sprintf("%s: %s", t.Host, msg))
	}
	return c.JSON(fiber.Map{"results": results, "failed": failed})
}
