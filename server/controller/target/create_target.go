package target

import (
	"ld_server/db"
	"ld_server/model"
	"ld_shared/dto"
	"ld_shared/error_response"
	"net/url"
	"strings"

	"github.com/gofiber/fiber/v2"
)

// CreateTargetRequest 创建部署目标的请求结构
type CreateTargetRequest struct {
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
	HealthCheckURL     string  `json:"healthCheckUrl"`
}

// CreateTarget 创建部署目标
func CreateTarget(c *fiber.Ctx) error {
	var req CreateTargetRequest
	if err := c.BodyParser(&req); err != nil {
		return error_response.NewErrorResponse(c, "参数无效")
	}

	// 验证必填字段
	if req.ServiceId == 0 || req.Host == "" || req.Port == 0 {
		return error_response.NewErrorResponse(c, "服务ID、主机地址和端口为必填项")
	}
	healthCheckURL, valid := normalizeHealthCheckURL(req.HealthCheckURL)
	if !valid {
		return error_response.NewErrorResponse(c, "健康检查 URL 必须是完整的 HTTP 或 HTTPS 地址")
	}

	// 构建模型对象
	if req.ServiceEnvironment != nil {
		if _, err := dto.ParseEnvironment(*req.ServiceEnvironment); err != nil {
			return error_response.NewErrorResponse(c, err.Error())
		}
	}
	target := model.DeployTarget{ServiceEnvironment: req.ServiceEnvironment,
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

	// 插入数据库
	if err := db.DB.Create(&target).Error; err != nil {
		return error_response.NewErrorResponse(c, "创建部署目标失败,"+err.Error())
	}

	return c.JSON(target)
}

func normalizeHealthCheckURL(value string) (string, bool) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", true
	}
	endpoint, err := url.Parse(value)
	return value, err == nil && endpoint.Hostname() != "" && (endpoint.Scheme == "http" || endpoint.Scheme == "https")
}

// normalizeOsType 归一化操作系统类型，默认为 windows
func normalizeOsType(osType string) string {
	if osType == model.OsTypeLinux {
		return model.OsTypeLinux
	}
	return model.OsTypeWindows
}
