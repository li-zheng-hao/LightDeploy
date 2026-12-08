package mcpserver

import (
	"context"
	"fmt"
	"ld_server/model"
	"ld_server/service/target"
	"log/slog"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"gorm.io/gorm"
)

type pageInput struct {
	Limit  int `json:"limit,omitempty" jsonschema:"Page size; defaults to 20, maximum 100"`
	Offset int `json:"offset,omitempty" jsonschema:"Number of rows to skip; defaults to 0"`
}

type page[T any] struct {
	Items      []T  `json:"items"`
	NextOffset *int `json:"nextOffset,omitempty"`
}

type serviceListInput struct {
	pageInput
	Environment string `json:"environment,omitempty" jsonschema:"Filter by exact environment name"`
}

type servicePageInput struct {
	pageInput
	ServiceID int `json:"serviceId" jsonschema:"LightDeploy service ID"`
}

type serviceView struct {
	ID           int    `gorm:"column:id" json:"id"`
	Name         string `gorm:"column:service_name" json:"serviceName"`
	Group        string `gorm:"column:group_name" json:"groupName"`
	Environment  string `json:"environment"`
	OnlyCopyFile bool   `json:"onlyCopyFile"`
	Comment      string `json:"comment"`
}

type targetView struct {
	ID        int    `gorm:"column:id" json:"id"`
	ServiceID int    `gorm:"column:service_id" json:"serviceId"`
	Host      string `json:"host"`
	Port      int    `json:"port"`
	OS        string `gorm:"column:os_type" json:"osType"`
	Comment   string `json:"comment"`
}

type historyView struct {
	ID         int       `gorm:"column:id" json:"id"`
	ServiceID  int       `gorm:"column:service_id" json:"serviceId"`
	DeployTime time.Time `json:"deployTime"`
	Comment    string    `json:"comment"`
}

type statusView struct {
	TargetID int    `json:"targetId"`
	Status   string `json:"status"`
}

func registerReadTools(server *mcp.Server, database *gorm.DB) {
	addTool(server, "list_services", "List configured LightDeploy services; optionally filter by environment.", true,
		func(ctx context.Context, in serviceListInput) (page[serviceView], error) {
			query := database.WithContext(ctx).Model(&model.DeployService{}).Order("id ASC")
			if in.Environment != "" {
				query = query.Where("environment = ?", in.Environment)
			}
			return readPage[serviceView](query, in.pageInput)
		})
	addTool(server, "list_targets", "List deployment targets configured for a LightDeploy service.", true,
		func(ctx context.Context, in servicePageInput) (page[targetView], error) {
			if in.ServiceID <= 0 {
				return page[targetView]{}, fmt.Errorf("serviceId 必须为正整数")
			}
			return readPage[targetView](targetQuery(database.WithContext(ctx), in.ServiceID), in.pageInput)
		})
	addTool(server, "get_service_status", "Get the status of each configured target. Copy-only services skip agent status queries.", true,
		func(ctx context.Context, in servicePageInput) (page[statusView], error) {
			if in.ServiceID <= 0 {
				return page[statusView]{}, fmt.Errorf("serviceId 必须为正整数")
			}
			var service model.DeployService
			if err := database.WithContext(ctx).Select("id", "service_name", "only_copy_file").First(&service, in.ServiceID).Error; err != nil {
				if err == gorm.ErrRecordNotFound {
					return page[statusView]{}, fmt.Errorf("服务 %d 不存在", in.ServiceID)
				}
				return page[statusView]{}, queryError(err)
			}
			targets, err := readPage[model.DeployTarget](targetQuery(database.WithContext(ctx), in.ServiceID).Select("id", "host", "port"), in.pageInput)
			if err != nil {
				return page[statusView]{}, err
			}
			statuses := target.QueryStatuses(ctx, service, targets.Items)
			result := page[statusView]{Items: make([]statusView, 0, len(statuses)), NextOffset: targets.NextOffset}
			for _, status := range statuses {
				result.Items = append(result.Items, statusView{TargetID: status.TargetId, Status: status.Status})
			}
			return result, nil
		})
	addTool(server, "list_deploy_history", "List successful deployment records for a service, newest first.", true,
		func(ctx context.Context, in servicePageInput) (page[historyView], error) {
			if in.ServiceID <= 0 {
				return page[historyView]{}, fmt.Errorf("serviceId 必须为正整数")
			}
			query := database.WithContext(ctx).Model(&model.DeployHistory{}).Where("service_id = ?", in.ServiceID).Order("deploy_time DESC, id DESC")
			return readPage[historyView](query, in.pageInput)
		})
}

func targetQuery(database *gorm.DB, serviceID int) *gorm.DB {
	return database.Model(&model.DeployTarget{}).Where("service_id = ?", serviceID).Order("id ASC")
}

func readPage[T any](query *gorm.DB, in pageInput) (page[T], error) {
	limit := in.Limit
	if limit == 0 {
		limit = 20
	}
	if limit < 1 || limit > 100 || in.Offset < 0 {
		return page[T]{}, fmt.Errorf("limit 须为 1 到 100，offset 不能为负数")
	}
	result := page[T]{Items: make([]T, 0)}
	if err := query.Limit(limit + 1).Offset(in.Offset).Find(&result.Items).Error; err != nil {
		return page[T]{}, queryError(err)
	}
	if len(result.Items) > limit {
		result.Items = result.Items[:limit]
		next := in.Offset + limit
		result.NextOffset = &next
	}
	return result, nil
}

func queryError(err error) error {
	slog.Error("MCP 数据查询失败", "error", err)
	return fmt.Errorf("查询 LightDeploy 数据失败")
}
