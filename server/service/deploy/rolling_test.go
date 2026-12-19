package deploy

import (
	"context"
	"encoding/json"
	"fmt"
	"ld_server/model"
	"ld_shared/dto"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestRollingReleasePreparationBarrierAndRollback(t *testing.T) {
	for _, fail := range []string{"prepare", "health", "none"} {
		t.Run(fail, func(t *testing.T) {
			root := t.TempDir()
			if err := os.WriteFile(filepath.Join(root, "app"), []byte("file"), 0644); err != nil {
				t.Fatal(err)
			}
			var mu sync.Mutex
			var events []string
			ready := make(chan struct{})
			pending := 0
			agent := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/deploy/compare-files":
					var req dto.CompareFilesRequest
					json.NewDecoder(r.Body).Decode(&req)
					json.NewEncoder(w).Encode(dto.CompareFilesResponse{FileInfos: req.FileInfos, SupportsContentHash: true, SupportsStaging: true})
				case "/api/deploy/prepare":
					id := r.FormValue("servicePath")
					mu.Lock()
					pending++
					if pending == 2 {
						close(ready)
					}
					mu.Unlock()
					select {
					case <-ready:
					case <-time.After(3 * time.Second):
						t.Error("preparation did not overlap")
					}
					if fail == "prepare" && id == "b" {
						http.Error(w, "disk full", 409)
						return
					}
					fmt.Fprintf(w, `{"id":%q}`, id)
				default:
					var req struct{ ID string }
					if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
						t.Error(err)
					}
					mu.Lock()
					defer mu.Unlock()
					events = append(events, strings.TrimPrefix(r.URL.Path, "/api/deploy/stage/")+":"+req.ID)
				}
			}))
			defer agent.Close()
			a := testDeployTarget(t, agent, "a")
			a.ServicePath = "a"
			b := a
			b.ServicePath = "b"
			if fail == "health" {
				a.HealthCheckURL = ":invalid"
			}
			err := deployRelease(context.Background(), &model.DeployService{OnlyCopyFile: true, ProjectPath: root}, []model.DeployTarget{a, b}, ReleaseOptions{UseFastMode: true}, func(string) {})
			if (err == nil) != (fail == "none") {
				t.Fatalf("outcome %s: %v", fail, err)
			}
			mu.Lock()
			defer mu.Unlock()
			want := map[string]string{"prepare": "cancel:a", "health": "activate:a rollback:a cancel:b", "none": "activate:a finish:a activate:b finish:b"}[fail]
			if strings.Join(events, " ") != want {
				t.Fatalf("expected %s, got %v", want, events)
			}
		})
	}
}
