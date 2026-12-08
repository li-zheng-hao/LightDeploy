package router_test

import (
	"encoding/json"
	"fmt"
	"ld_server/model"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCopyOnlyServiceSkipsRuntimeStatus(t *testing.T) {
	database := mcpTestDB(t)
	static := model.DeployService{ServiceName: "static", OnlyCopyFile: true}
	worker := model.DeployService{ServiceName: "worker"}
	agent := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("serviceName") != worker.ServiceName {
			t.Error("agent received a runtime status request for the copy-only service")
			http.NotFound(w, r)
			return
		}
		fmt.Fprint(w, `{"status":"正在运行","message":""}`)
	}))
	defer agent.Close()
	host, port := mcpTestAgentAddress(t, agent)
	for _, service := range []*model.DeployService{&static, &worker} {
		insertMCPFixture(t, database, service)
		insertMCPFixture(t, database, &model.DeployTarget{ServiceId: service.Id, Host: host, Port: port})
	}

	t.Setenv("LIGHTDEPLOY_MCP_TOKEN", testToken)
	app := newMCPTestApp()
	for _, tc := range []struct {
		path string
		want string
	}{
		{fmt.Sprintf("/api/service/status/%d", static.Id), `[{"targetId":1,"status":"仅复制文件","message":""}]`},
		{fmt.Sprintf("/api/service/status/%d", worker.Id), `[{"targetId":2,"status":"正在运行","message":""}]`},
		{"/api/metric/overview", `"statusSummary":{"running":1,"stopped":0,"notInstalled":0,"error":0}`},
	} {
		resp, err := app.Test(httptest.NewRequest(http.MethodGet, tc.path, nil), 2000)
		if err != nil {
			t.Fatal(err)
		}
		var body json.RawMessage
		err = json.NewDecoder(resp.Body).Decode(&body)
		resp.Body.Close()
		if err != nil || resp.StatusCode != http.StatusOK || !strings.Contains(string(body), tc.want) {
			t.Errorf("GET %s returned HTTP %d, %s (%v), want %s", tc.path, resp.StatusCode, body, err, tc.want)
		}
	}

	result := mcpTool(t, app, "get_service_status", fmt.Sprintf(`{"serviceId":%d}`, static.Id), false)
	if !strings.Contains(string(result), `"status":"仅复制文件"`) {
		t.Errorf("MCP returned %s for copy-only service", result)
	}
}
