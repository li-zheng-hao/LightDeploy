package deploy

import (
	"context"
	"ld_server/service/deploy"
	"ld_shared/error_response"

	sse_utils "ld_shared/sse"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
)

type DeployServiceRequest struct {
	PrepareConcurrency int    `json:"prepareConcurrency"`
	DeployConcurrency  int    `json:"deployConcurrency"`
	ServiceId          int    `json:"serviceId"`
	TargetIds          []int  `json:"targetIds"`
	Comment            string `json:"comment"`
	// 快速模式，元数据初筛后按需校验文件内容
	UseFastMode bool `json:"useFastMode"`
	// 是否发送企业微信通知
	SendWecomNotify bool   `json:"sendWecomNotify"`
	TaskID          string `json:"taskId"`
}

func DeployService(c *fiber.Ctx) error {
	var request DeployServiceRequest
	if err := c.BodyParser(&request); err != nil {
		return error_response.NewErrorResponse(c, err.Error())
	}
	sendMessage := sse_utils.SendMessage
	if request.TaskID != "" {
		if _, err := uuid.Parse(request.TaskID); err != nil {
			return error_response.NewErrorResponse(c, "部署任务编号无效")
		}
		if err := sse_utils.DeploymentLogs.Start(request.TaskID); err != nil {
			return error_response.NewErrorResponse(c, err.Error())
		}
		defer sse_utils.DeploymentLogs.Finish(request.TaskID)
		sendMessage = sse_utils.TaskSender(request.TaskID)
	}
	deployService, targets, err := deploy.ValidateDeployRequest(request.ServiceId, request.TargetIds)
	if err != nil {
		sendMessage("部署失败: " + err.Error())
		return error_response.NewErrorResponse(c, err.Error())
	}

	release, err := deploy.AcquireRelease(deployService.Id)
	if err != nil {
		sendMessage("部署失败: " + err.Error())
		return error_response.NewErrorResponse(c, err.Error())
	}
	defer release()

	if err := deploy.RunRelease(context.Background(), deployService, *targets, deploy.ReleaseOptions{PrepareConcurrency: request.PrepareConcurrency, DeployConcurrency: request.DeployConcurrency,
		Comment:          request.Comment,
		UseFastMode:      request.UseFastMode,
		SendWecomNotify:  request.SendWecomNotify,
		IncludeAgentLogs: true,
	}, sendMessage); err != nil {
		return error_response.NewErrorResponse(c, err.Error())
	}
	return c.JSON(fiber.Map{
		"message": "部署成功",
	})
}

func CreateDeployTask(c *fiber.Ctx) error {
	return c.JSON(fiber.Map{"taskId": uuid.NewString()})
}
