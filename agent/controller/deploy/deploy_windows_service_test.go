package deploy

import (
	"bytes"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"
)

func TestDeployRejectsInvalidZipBeforeStoppingService(t *testing.T) {
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	if err := form.WriteField("serviceName", "LightDeployNonexistentTestService"); err != nil {
		t.Fatal(err)
	}
	if err := form.WriteField("servicePath", t.TempDir()); err != nil {
		t.Fatal(err)
	}
	file, err := form.CreateFormFile("file", "invalid.zip")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(file, "invalid zip data"); err != nil {
		t.Fatal(err)
	}
	if err := form.Close(); err != nil {
		t.Fatal(err)
	}

	app := fiber.New()
	app.Post("/deploy", DeployWindowsService)
	req := httptest.NewRequest(http.MethodPost, "/deploy", &body)
	req.Header.Set("Content-Type", form.FormDataContentType())
	resp, err := app.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	response, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(string(response), "压缩包无效") {
		t.Fatalf("status = %d, response = %s, want invalid zip error", resp.StatusCode, response)
	}
}

func TestRetryDeploymentStepContinuesPastFiveAttempts(t *testing.T) {
	attempts := 0
	err := retryDeploymentStep("解压文件", time.Second, time.Millisecond, func() error {
		attempts++
		if attempts <= 5 {
			return errors.New("文件仍被服务占用")
		}
		return nil
	})
	if err != nil || attempts != 6 {
		t.Fatalf("重试结果 = %v，尝试 %d 次，期望第 6 次成功", err, attempts)
	}
}

func TestRetryDeploymentStepStopsAtDeadline(t *testing.T) {
	const timeout = 20 * time.Millisecond
	locked := errors.New("文件仍被服务占用")
	attempts := 0
	started := time.Now()
	err := retryDeploymentStep("解压文件", timeout, time.Second, func() error {
		attempts++
		return locked
	})
	if elapsed := time.Since(started); elapsed < timeout || elapsed >= time.Second {
		t.Fatalf("等待时间 = %v，期望等到超时且早于下一次重试", elapsed)
	}
	if attempts != 1 || !errors.Is(err, locked) || !strings.Contains(err.Error(), "超时") {
		t.Fatalf("重试结果 = %v，尝试 %d 次，期望超时并保留原始错误", err, attempts)
	}
}

func TestRetryDeploymentStepCountsFirstAttemptAgainstTimeout(t *testing.T) {
	const timeout = 20 * time.Millisecond
	locked := errors.New("文件仍被服务占用")
	attempts := 0
	err := retryDeploymentStep("解压文件", timeout, time.Millisecond, func() error {
		attempts++
		if attempts == 1 {
			time.Sleep(timeout)
		}
		return locked
	})
	if attempts != 1 || !errors.Is(err, locked) {
		t.Fatalf("重试结果 = %v，尝试 %d 次，期望首次尝试耗尽重试窗口", err, attempts)
	}
}
