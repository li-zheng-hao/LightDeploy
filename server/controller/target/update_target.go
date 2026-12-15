package target

import (
	"ld_server/db"
	"ld_server/model"
	"ld_shared/dto"
	"ld_shared/error_response"

	"github.com/gofiber/fiber/v2"
)

// UpdateTargetRequest 更新部署目标的请求结构
type UpdateTargetRequest struct {
	Id                 int     `json:"id"`
	ServiceId          int     `json:"serviceId"`
	Host               string  `json:"host"`
	Port               int     `json:"port"`
	SecretKey          string  `json:"secretKey"`
	ServicePath        string  `json:"servicePath"`
	Comment            string  `json:"comment"`
	ExePath            string  `json:"exePath"`
	ExeParams          string  `json:"exeParams"`
	OsType             string  `json:"osType"`
	ServiceEnvironment *string `json:"serviceEnvironment"`
	HealthCheckURL     *string `json:"healthCheckUrl"`
}

// SuccessResponse 成功响应结构
type SuccessResponse struct {
	Message string `json:"message"`
}

// UpdateTarget 更新部署目标
func UpdateTarget(c *fiber.Ctx) error {
	var req UpdateTargetRequest
	if err := c.BodyParser(&req); err != nil {
		return error_response.NewErrorResponse(c, "参数无效")
	}

	// 验证记录是否存在
	var existingTarget model.DeployTarget
	if err := db.DB.First(&existingTarget, req.Id).Error; err != nil {
		return error_response.NewErrorResponse(c, "部署目标不存在")
	}
	healthCheckURL := existingTarget.HealthCheckURL
	if req.HealthCheckURL != nil {
		var valid bool
		healthCheckURL, valid = normalizeHealthCheckURL(*req.HealthCheckURL)
		if !valid {
			return error_response.NewErrorResponse(c, "健康检查 URL 必须是完整的 HTTP 或 HTTPS 地址")
		}
	}

	// 构建更新对象
	if req.ServiceEnvironment == nil {
		req.ServiceEnvironment = existingTarget.ServiceEnvironment
	}
	if req.ServiceEnvironment != nil {
		if _, err := dto.ParseEnvironment(*req.ServiceEnvironment); err != nil {
			return error_response.NewErrorResponse(c, err.Error())
		}
	}
	target := model.DeployTarget{ServiceEnvironment: req.ServiceEnvironment,
		Id:             req.Id,
		ServiceId:      req.ServiceId,
		Host:           req.Host,
		Port:           req.Port,
		SecretKey:      req.SecretKey,
		ServicePath:    req.ServicePath,
		Comment:        req.Comment,
		ExePath:        req.ExePath,
		ExeParams:      req.ExeParams,
		OsType:         normalizeOsType(req.OsType),
		HealthCheckURL: healthCheckURL,
	}

	// 更新记录
	if err := db.DB.Save(&target).Error; err != nil {
		return error_response.NewErrorResponse(c, "更新部署目标失败")
	}

	return c.JSON(SuccessResponse{Message: "更新成功"})
}
