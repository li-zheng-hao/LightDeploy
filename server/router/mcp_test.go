package router_test

import (
	"archive/zip"
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"ld_server/db"
	"ld_server/model"
	"ld_server/router"
	"ld_shared/dto"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

const testToken = "mcp-integration-test-token"

func TestMCPAccess(t *testing.T) {
	for _, tc := range []struct {
		name, configuredToken, authorization, origin, method string
		want                                                 int
	}{
		{name: "disabled", method: "POST", want: 404},
		{name: "missing token", configuredToken: testToken, method: "POST", want: 401},
		{name: "wrong token", configuredToken: testToken, authorization: "Bearer wrong", method: "POST", want: 401},
		{name: "browser origin", configuredToken: testToken, authorization: "Bearer " + testToken, origin: "https://other.example", method: "POST", want: 403},
		{name: "no standalone SSE stream", configuredToken: testToken, authorization: "Bearer " + testToken, method: "GET", want: 405},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("LIGHTDEPLOY_MCP_TOKEN", tc.configuredToken)
			r := mcpRequest(tc.method, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
			r.Header.Set("Authorization", tc.authorization)
			if tc.origin != "" {
				r.Header.Set("Origin", tc.origin)
			}
			assertHTTPStatus(t, newMCPTestApp(), r, tc.want)
		})
	}
}

func TestMCPRejectsOversizedBodyBeforeReading(t *testing.T) {
	t.Setenv("LIGHTDEPLOY_MCP_TOKEN", testToken)
	app := fiber.New(fiber.Config{DisableStartupMessage: true, BodyLimit: 1024 * 1024})
	router.RegisterRoutes(app)
	server, client := net.Pipe()
	defer client.Close()
	defer server.Close()
	go app.Server().ServeConn(server)
	if err := client.SetDeadline(time.Now().Add(2 * time.Second)); err != nil {
		t.Fatal(err)
	}
	// Send only headers. The server must reject the length without waiting for a body.
	if _, err := fmt.Fprint(client, "POST /mcp HTTP/1.1\r\nHost: localhost\r\nContent-Length: 65537\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	resp, err := http.ReadResponse(bufio.NewReader(client), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected 413 before reading the body, got %d", resp.StatusCode)
	}
}

func TestMCPReadOnlyTools(t *testing.T) {
	database := mcpTestDB(t)
	service := model.DeployService{ServiceName: "billing", Environment: "test", ProjectPath: "private-source-path", WecomWebhookKey: "private-webhook"}
	insertMCPFixture(t, database, &service)
	agent := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/service/get-windows-service-status" || r.URL.Query().Get("serviceName") != "billing" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		fmt.Fprint(w, `{"status":"running","message":"private-status-details"}`)
	}))
	t.Cleanup(agent.Close)
	host, port := mcpTestAgentAddress(t, agent)
	target := model.DeployTarget{ServiceId: service.Id, Host: host, Port: port, SecretKey: "private-agent-key", ServicePath: "private-service-path"}
	insertMCPFixture(t, database, &target)
	insertMCPFixture(t, database, &model.DeployHistory{ServiceId: service.Id, DeployTime: time.Now(), Comment: "release 42"})
	other := model.DeployService{ServiceName: "worker", Environment: "prod"}
	insertMCPFixture(t, database, &other)

	t.Setenv("LIGHTDEPLOY_MCP_TOKEN", testToken)
	t.Setenv("LIGHTDEPLOY_MCP_ENABLE_DEPLOY", "")
	app := newMCPTestApp()
	initialize := mcpRPC(t, app, "initialize", `{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"test","version":"1"}}`)
	if !strings.Contains(string(initialize), `"name":"lightdeploy"`) || !strings.Contains(string(initialize), `"protocolVersion":"2025-11-25"`) {
		t.Fatalf("unexpected initialize reply: %s", initialize)
	}
	assertHTTPStatus(t, app, mcpRequest("POST", `{"jsonrpc":"2.0","method":"notifications/initialized"}`), http.StatusAccepted)
	splitAccept := mcpRequest("POST", `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`)
	splitAccept.Header.Set("Accept", "application/json")
	splitAccept.Header.Add("Accept", "text/event-stream")
	assertHTTPStatus(t, app, splitAccept, http.StatusOK)
	tools := string(mcpRPC(t, app, "tools/list", `{}`))
	for _, name := range []string{"list_services", "list_targets", "get_service_status", "list_deploy_history"} {
		if !strings.Contains(tools, `"name":"`+name+`"`) {
			t.Errorf("missing tool %s in %s", name, tools)
		}
	}
	if strings.Contains(tools, `"name":"deploy_service"`) {
		t.Fatal("deployment advertised in read-only mode")
	}
	for _, tc := range []struct{ name, args, want, excluded string }{
		{"list_services", `{"environment":"test","limit":1}`, `"serviceName":"billing"`, "worker"},
		{"list_targets", `{"serviceId":1}`, `"host":"127.0.0.1"`, "private-agent-key"},
		{"get_service_status", `{"serviceId":1}`, `"status":"running"`, "private-status-details"},
		{"list_deploy_history", `{"serviceId":1}`, `"comment":"release 42"`, "private-webhook"},
	} {
		result := string(mcpTool(t, app, tc.name, tc.args, false))
		if !strings.Contains(result, tc.want) || strings.Contains(result, tc.excluded) || strings.Contains(result, "private-") {
			t.Errorf("%s returned %s", tc.name, result)
		}
	}
	mcpTool(t, app, "list_targets", `{"serviceId":0}`, true)
}

func TestMCPDeploymentReportsOutcome(t *testing.T) {
	database := mcpTestDB(t)
	project := t.TempDir()
	if err := os.WriteFile(filepath.Join(project, "app.txt"), []byte("build output"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, "unchanged.txt"), []byte("already deployed"), 0644); err != nil {
		t.Fatal(err)
	}
	// A control character makes URL parsing fail locally, without sending a real notification.
	service := model.DeployService{ServiceName: "billing", ProjectPath: project, OnlyCopyFile: true, WecomWebhookKey: "private-webhook\tinvalid"}
	insertMCPFixture(t, database, &service)
	var uploads atomic.Int32
	var rejectUpload atomic.Bool
	allowUpload := make(chan struct{})
	var release = func() { close(allowUpload) }
	agent := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/deploy/compare-files" {
			var request dto.CompareFilesRequest
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
				t.Error(err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			for _, f := range request.FileInfos {
				if f.FileRelativePath == "app.txt" {
					json.NewEncoder(w).Encode(dto.CompareFilesResponse{FileInfos: []dto.CompareFileInfo{f}, SupportsContentHash: true})
					return
				}
			}
			t.Error("app.txt missing from the fast-mode comparison")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if r.URL.Path != "/api/deploy/deploy-windows-service" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		select {
		case <-allowUpload:
		case <-r.Context().Done():
			return
		}
		uploads.Add(1)
		if rejectUpload.Load() {
			http.Error(w, "test upload rejected", http.StatusBadGateway)
			return
		}
		file, _, err := r.FormFile("file")
		if err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		defer file.Close()
		data, _ := io.ReadAll(file)
		archive, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
		if err != nil || len(archive.File) != 1 || archive.File[0].Name != "app.txt" || r.FormValue("serviceName") != "billing" {
			t.Errorf("wrong release was uploaded: %v", err)
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	t.Cleanup(agent.Close)
	defer func() { release() }()
	host, port := mcpTestAgentAddress(t, agent)
	insertMCPFixture(t, database, &model.DeployTarget{ServiceId: service.Id, Host: host, Port: port, ServicePath: "test-target"})

	t.Setenv("LIGHTDEPLOY_MCP_TOKEN", testToken)
	t.Setenv("LIGHTDEPLOY_MCP_ENABLE_DEPLOY", "true")
	app := newMCPTestApp()
	mcpTool(t, app, "deploy_service", `{"serviceId":1,"targetIds":[1],"confirm":false}`, true)
	mcpTool(t, app, "deploy_service", `{"serviceId":1,"targetIds":[1,99],"confirm":true}`, true)
	if uploads.Load() != 0 {
		t.Fatal("unconfirmed deployment or invalid targets caused an upload")
	}
	const args = `{"serviceId":1,"targetIds":[1],"confirm":true,"comment":"release 42"}`
	firstTask := mcpDeployTaskID(t, app, args)
	firstArgs := fmt.Sprintf(`{"taskId":%q}`, firstTask)
	if result := mcpTool(t, app, "get_deploy_task", firstArgs, false); !strings.Contains(string(result), `"status":"running"`) {
		t.Fatalf("deployment did not return before upload completed: %s", result)
	}
	mcpTool(t, app, "deploy_service", args, true)
	assertHTTPStatus(t, app, httptest.NewRequest(http.MethodGet, "/api/deploy/tasks/"+firstTask+"/logs", nil), http.StatusGone)
	release()
	release = func() {}
	const notificationFailed = "企业微信通知发送失败"
	if logs := waitMCPDeployment(t, app, firstTask, "succeeded"); !strings.Contains(string(logs), notificationFailed) || strings.Contains(string(logs), "private-webhook") {
		t.Error("omitting sendWecomNotify should attempt a notification and keep the webhook key out of task logs")
	}
	rejectUpload.Store(true)
	const silentArgs = `{"serviceId":1,"targetIds":[1],"confirm":true,"sendWecomNotify":false}`
	if logs := waitMCPDeployment(t, app, mcpDeployTaskID(t, app, silentArgs), "failed"); strings.Contains(string(logs), notificationFailed) {
		t.Errorf("sendWecomNotify: false should skip notification handling: %s", logs)
	}
	if uploads.Load() != 2 {
		t.Fatalf("got %d uploads, want one per accepted deployment", uploads.Load())
	}
	var histories []model.DeployHistory
	if err := database.Find(&histories).Error; err != nil || len(histories) != 1 || histories[0].Comment != "release 42" {
		t.Fatalf("history must contain only the successful deployment: %+v, %v", histories, err)
	}
	if err := database.Model(&service).Update("project_path", filepath.Join(project, "missing")).Error; err != nil {
		t.Fatal(err)
	}
	rejectUpload.Store(false)
	waitMCPDeployment(t, app, mcpDeployTaskID(t, app, args), "failed")
	if uploads.Load() != 2 {
		t.Fatal("a missing source directory caused an upload")
	}
	if err := database.Model(&service).Update("project_path", project).Error; err != nil {
		t.Fatal(err)
	}
	if err := database.Migrator().DropTable(&model.DeployHistory{}); err != nil {
		t.Fatal(err)
	}
	const notifyArgs = `{"serviceId":1,"targetIds":[1],"confirm":true,"sendWecomNotify":true}`
	if logs := waitMCPDeployment(t, app, mcpDeployTaskID(t, app, notifyArgs), "history_failed"); !strings.Contains(string(logs), notificationFailed) {
		t.Error("sendWecomNotify: true should invoke notification handling")
	}
	if uploads.Load() != 3 {
		t.Fatal("a history write failure must be reported after completing the upload")
	}
}

func TestMCPDeploymentToolArguments(t *testing.T) {
	t.Setenv("LIGHTDEPLOY_MCP_TOKEN", testToken)
	t.Setenv("LIGHTDEPLOY_MCP_ENABLE_DEPLOY", "true")
	app := newMCPTestApp()
	result := mcpRPC(t, app, "tools/list", `{}`)
	var list struct {
		Tools []struct {
			Name        string
			InputSchema struct{ Properties map[string]json.RawMessage }
		}
	}
	if err := json.Unmarshal(result, &list); err != nil {
		t.Fatal(err)
	}
	for _, tool := range list.Tools {
		if tool.Name != "deploy_service" {
			continue
		}
		if _, ok := tool.InputSchema.Properties["useFastMode"]; ok {
			t.Error("deploy_service must not let callers select the deploy mode")
		}
		if _, ok := tool.InputSchema.Properties["sendWecomNotify"]; !ok {
			t.Error("deploy_service must expose the notification option")
		}
		request := mcpRequest("POST", `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"deploy_service","arguments":{"serviceId":1,"targetIds":[1],"confirm":false,"useFastMode":false}}}`)
		response, err := app.Test(request, 2000)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		var reply struct {
			Error struct{ Code int }
		}
		if err := json.NewDecoder(response.Body).Decode(&reply); err != nil || reply.Error.Code != -32602 {
			t.Fatalf("obsolete useFastMode argument should be rejected: %+v, %v", reply, err)
		}
		return
	}
	t.Fatal("deploy_service was not listed")
}

func newMCPTestApp() *fiber.App {
	app := fiber.New(fiber.Config{DisableStartupMessage: true})
	router.RegisterRoutes(app)
	return app
}

func mcpRequest(method, body string) *http.Request {
	r := httptest.NewRequest(method, "/mcp", strings.NewReader(body))
	r.Header.Set("Authorization", "Bearer "+testToken)
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Accept", "application/json, text/event-stream")
	return r
}

func assertHTTPStatus(t *testing.T, app *fiber.App, r *http.Request, want int) {
	t.Helper()
	resp, err := app.Test(r, 2000)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != want {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("%s %s: got %d, want %d: %s", r.Method, r.URL, resp.StatusCode, want, body)
	}
}

func mcpRPC(t *testing.T, app *fiber.App, method, params string) json.RawMessage {
	t.Helper()
	r := mcpRequest("POST", fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":%q,"params":%s}`, method, params))
	if method != "initialize" {
		r.Header.Set("MCP-Protocol-Version", "2025-11-25")
	}
	resp, err := app.Test(r, 2000)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("%s returned HTTP %d: %s", method, resp.StatusCode, body)
	}
	var reply struct {
		Result json.RawMessage
		Error  json.RawMessage
	}
	if err := json.NewDecoder(resp.Body).Decode(&reply); err != nil || reply.Result == nil || reply.Error != nil {
		t.Fatalf("%s invalid reply: %+v, %v", method, reply, err)
	}
	return reply.Result
}

func mcpTool(t *testing.T, app *fiber.App, name, arguments string, wantError bool) json.RawMessage {
	t.Helper()
	result := mcpRPC(t, app, "tools/call", fmt.Sprintf(`{"name":%q,"arguments":%s}`, name, arguments))
	var toolReply struct {
		IsError           bool
		StructuredContent json.RawMessage
	}
	if err := json.Unmarshal(result, &toolReply); err != nil || toolReply.IsError != wantError {
		t.Fatalf("unexpected %s result: %s, %v", name, result, err)
	}
	return toolReply.StructuredContent
}

func mcpDeployTaskID(t *testing.T, app *fiber.App, args string) string {
	t.Helper()
	var task struct{ TaskID string }
	result := mcpTool(t, app, "deploy_service", args, false)
	if err := json.Unmarshal(result, &task); err != nil || task.TaskID == "" {
		t.Fatalf("no task ID in %s: %v", result, err)
	}
	return task.TaskID
}

func waitMCPDeployment(t *testing.T, app *fiber.App, taskID, want string) json.RawMessage {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		var task struct {
			Status string
			Events []struct{ Message string }
		}
		result := mcpTool(t, app, "get_deploy_task", fmt.Sprintf(`{"taskId":%q}`, taskID), false)
		if err := json.Unmarshal(result, &task); err != nil {
			t.Fatalf("invalid task status %s: %v", result, err)
		}
		if task.Status != "running" {
			if task.Status != want || len(task.Events) == 0 {
				t.Fatalf("wanted status %s and logs, got %s", want, result)
			}
			return result
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("deployment did not finish")
	return nil
}

func mcpTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	database, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "data.db")), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	conn, err := database.DB()
	if err != nil {
		t.Fatal(err)
	}
	conn.SetMaxOpenConns(1)
	previous := db.DB
	db.DB = database
	t.Cleanup(func() { db.DB = previous; conn.Close() })
	if err := database.AutoMigrate(&model.DeployService{}, &model.DeployTarget{}, &model.DeployHistory{}); err != nil {
		t.Fatal(err)
	}
	return database
}

func insertMCPFixture(t *testing.T, database *gorm.DB, value any) {
	t.Helper()
	if err := database.Create(value).Error; err != nil {
		t.Fatal(err)
	}
}

func mcpTestAgentAddress(t *testing.T, agent *httptest.Server) (string, int) {
	t.Helper()
	host, portText, err := net.SplitHostPort(agent.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		t.Fatal(err)
	}
	return host, port
}
