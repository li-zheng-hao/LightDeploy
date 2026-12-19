//go:build windows

package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

type windowsManager struct{}

func newManager() Manager {
	return &windowsManager{}
}

// Install 使用 SCM 安装 Windows 服务
func (m *windowsManager) Install(serviceName, exePath, exeParams, workDir string) error {
	c, err := mgr.Connect()
	if err != nil {
		return err
	}
	defer c.Disconnect()

	slog.Info("安装服务", "exePath", exePath)

	// 将 exeParams 按空格拆分成数组
	params := strings.Fields(exeParams)

	// 创建服务
	s, err := c.CreateService(serviceName, exePath, mgr.Config{
		StartType:        mgr.StartAutomatic,
		DelayedAutoStart: true,
		DisplayName:      serviceName,                     // 显示名称
		Description:      "Installed by ld_agent service", // 服务描述
	}, params...)
	if err != nil {
		return err
	}
	defer s.Close()

	return nil
}

// Start 启动 Windows 服务
func (m *windowsManager) Start(serviceName string) error {
	c, err := mgr.Connect()
	if err != nil {
		return err
	}
	defer c.Disconnect()

	s, err := c.OpenService(serviceName)
	if err != nil {
		return err
	}
	defer s.Close()

	environmentMu.Lock()
	defer environmentMu.Unlock()
	if err := s.Start(); err != nil {
		return err
	}
	if err := clearEnvironmentPending(serviceName); err != nil {
		slog.Warn("清理环境变量待重启标记失败", "error", err)
	}
	return nil
}

// Stop 停止 Windows 服务
func (m *windowsManager) Stop(serviceName string) error {
	c, err := mgr.Connect()
	if err != nil {
		return err
	}
	defer c.Disconnect()

	s, err := c.OpenService(serviceName)
	if err != nil {
		return err
	}
	defer s.Close()

	_, err = s.Control(svc.Stop)
	return err
}

func (m *windowsManager) StopAndWait(ctx context.Context, serviceName string) error {
	return waitForWindowsStop(ctx, func() error {
		c, err := mgr.Connect()
		if err != nil {
			return err
		}
		defer c.Disconnect()

		s, err := c.OpenService(serviceName)
		if err != nil {
			return err
		}
		defer s.Close()

		return stopWindowsService(ctx, s, 100*time.Millisecond)
	})
}

// SCM 调用不支持取消，超时后由执行调用的协程负责关闭句柄。
func waitForWindowsStop(ctx context.Context, stop func() error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	result := make(chan error, 1)
	go func() { result <- stop() }()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case err := <-result:
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return err
	}
}

type windowsServiceControl interface {
	Query() (svc.Status, error)
	Control(svc.Cmd) (svc.Status, error)
}

func stopWindowsService(ctx context.Context, service windowsServiceControl, interval time.Duration) error {
	started := time.Now()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	stopRequested := false

	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		status, err := service.Query()
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		switch status.State {
		case svc.Stopped:
			return nil
		case svc.StopPending, svc.StartPending, svc.PausePending, svc.ContinuePending:
			// 等待状态切换完成，再判断是否需要发送停止指令。
		default:
			if !stopRequested {
				_, err := service.Control(svc.Stop)
				switch {
				case err == nil:
					stopRequested = true
				case errors.Is(err, windows.ERROR_SERVICE_NOT_ACTIVE):
					return ctx.Err()
				case errors.Is(err, windows.ERROR_SERVICE_CANNOT_ACCEPT_CTRL):
					// 状态可能在查询后发生变化，下次轮询时重新确认。
				default:
					return err
				}
			}
		}

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
			if interval == 100*time.Millisecond && time.Since(started) >= 2*time.Second {
				interval = 250 * time.Millisecond
				ticker.Reset(interval)
			} else if interval == 250*time.Millisecond && time.Since(started) >= 10*time.Second {
				interval = 500 * time.Millisecond
				ticker.Reset(interval)
			}
		}
	}
}

// Delete 删除 Windows 服务
func (m *windowsManager) Delete(serviceName string) error {
	c, err := mgr.Connect()
	if err != nil {
		return err
	}
	defer c.Disconnect()

	s, err := c.OpenService(serviceName)
	if err != nil {
		return err
	}
	defer s.Close()

	// 查询服务状态
	status, err := s.Query()
	if err != nil {
		return err
	}

	if status.State == svc.Running || status.State == svc.StartPending {
		slog.Info("服务正在运行，尝试停止", "service", serviceName)
		_, err := s.Control(svc.Stop)
		if err != nil {
			return err
		}
		// 等待服务停止
		for i := 0; i < 30; i++ { // 最多等30秒
			status, err = s.Query()
			if err != nil {
				return err
			}
			if status.State == svc.Stopped {
				break
			}
			time.Sleep(1 * time.Second)
		}
		if status.State != svc.Stopped {
			return fmt.Errorf("服务停止超时: %s", serviceName)
		}
	}
	time.Sleep(1 * time.Second)
	// 删除服务
	if err := s.Delete(); err != nil {
		return err
	}
	slog.Info("服务删除成功", "service", serviceName)
	return nil
}

// IsRunning 判断 Windows 服务是否正在运行
func (m *windowsManager) IsRunning(serviceName string) (bool, error) {
	state, err := queryState(serviceName)
	if err != nil {
		return false, err
	}
	return state == svc.Running, nil
}

// GetStatusText 获取 Windows 服务的可读状态
func (m *windowsManager) GetStatusText(serviceName string) (string, error) {
	state, err := queryState(serviceName)
	if err != nil {
		return "", err
	}
	return windowsStatusText(state), nil
}

// queryState 查询 Windows 服务的原始状态
func queryState(serviceName string) (svc.State, error) {
	c, err := mgr.Connect()
	if err != nil {
		return 0, err
	}
	defer c.Disconnect()

	s, err := c.OpenService(serviceName)
	if err != nil {
		return 0, err
	}
	defer s.Close()

	status, err := s.Query()
	if err != nil {
		return 0, err
	}
	return status.State, nil
}

// windowsStatusText 将 Windows 服务状态码转换为可读文本
func windowsStatusText(state svc.State) string {
	switch state {
	case svc.Stopped:
		return "已停止"
	case svc.StartPending:
		return "正在启动"
	case svc.StopPending:
		return "正在停止"
	case svc.Running:
		return "正在运行"
	case svc.ContinuePending:
		return "正在继续"
	case svc.PausePending:
		return "正在暂停"
	case svc.Paused:
		return "已暂停"
	default:
		return "未知状态"
	}
}

// EnsureExecutable Windows 下可执行权限由扩展名决定，无需处理
func EnsureExecutable(path string) error {
	return nil
}
