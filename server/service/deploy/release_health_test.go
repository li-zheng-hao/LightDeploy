package deploy

import (
	"context"
	"encoding/json"
	"errors"
	"ld_server/model"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

func TestReleaseChecksTargetHealthAfterDeployment(t *testing.T) {
	for _, tc := range []struct {
		name string
		fast bool
	}{
		{name: "full"},
		{name: "fast", fast: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "app.txt"), []byte("release"), 0644); err != nil {
				t.Fatal(err)
			}
			var deployed atomic.Bool
			var probes atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/deploy/compare-files":
					var request struct{ FileInfos []json.RawMessage }
					if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
						t.Error(err)
						w.WriteHeader(http.StatusBadRequest)
						return
					}
					json.NewEncoder(w).Encode(map[string]any{"fileInfos": request.FileInfos, "supportsContentHash": true})
				case "/api/deploy/deploy-windows-service":
					deployed.Store(true)
					w.WriteHeader(http.StatusOK)
				case "/health":
					if !deployed.Load() || r.Method != http.MethodGet {
						t.Errorf("unexpected health probe: method=%s, deployed=%t", r.Method, deployed.Load())
					}
					if probes.Add(1) == 1 {
						w.WriteHeader(http.StatusNoContent)
						return
					}
					w.WriteHeader(http.StatusOK)
				default:
					http.NotFound(w, r)
				}
			}))
			defer server.Close()
			target := testDeployTarget(t, server, "target")
			data, err := json.Marshal(map[string]string{"healthCheckUrl": server.URL + "/health"})
			if err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(data, &target); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			service := &model.DeployService{ProjectPath: dir, OnlyCopyFile: true}
			if err := deployRelease(ctx, service, []model.DeployTarget{target}, ReleaseOptions{UseFastMode: tc.fast}, func(string) {}); err != nil {
				t.Fatal(err)
			}
			if got := probes.Load(); got != 2 {
				t.Fatalf("health probes = %d, want 2 (204 followed by 200)", got)
			}
		})
	}
}

func TestReleaseHealthCheckHonorsCancellationDuringRequest(t *testing.T) {
	dir := t.TempDir()
	started := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-r.Context().Done()
	}))
	defer server.Close()
	var target model.DeployTarget
	if err := json.Unmarshal([]byte(`{"healthCheckUrl":"`+server.URL+`"}`), &target); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	result := make(chan error, 1)
	go func() {
		result <- deployRelease(ctx, &model.DeployService{ProjectPath: dir}, []model.DeployTarget{target}, ReleaseOptions{UseFastMode: true}, func(string) {})
	}()
	select {
	case <-started:
		cancel()
	case err := <-result:
		t.Fatalf("release returned before health check: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("health check did not start")
	}
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("release error = %v, want context cancellation", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("health check did not return after cancellation")
	}
}
