package deploy

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"ld_server/model"
	"ld_shared/dto"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReleasePackageReuseAndStreaming(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "lib"), 0755); err != nil {
		t.Fatal(err)
	}
	contents := map[string]string{"lib/app.dll": strings.Repeat("abc", 40000), "配置.json": "版本 2", "ignore.txt": "ignore"}
	for name, content := range contents {
		if err := os.WriteFile(filepath.Join(root, name), []byte(content), 0644); err != nil {
			t.Fatal(err)
		}
	}
	var log bytes.Buffer
	agent := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/deploy/compare-files":
			var req dto.CompareFilesRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil || len(req.FileInfos) != 2 {
				t.Errorf("unexpected manifest: %v %v", req, err)
				w.WriteHeader(400)
				return
			}
			files := req.FileInfos
			switch req.ServicePath {
			case "two":
				files[0], files[1] = files[1], files[0]
			case "three":
				files = files[:1]
			}
			json.NewEncoder(w).Encode(dto.CompareFilesResponse{FileInfos: files, SupportsContentHash: true})
		case "/api/deploy/deploy-windows-service":
			if r.ContentLength <= 0 || len(r.TransferEncoding) != 0 {
				t.Error("expected fixed-length multipart request")
			}
			f, header, err := r.FormFile("file")
			if err != nil {
				t.Error(err)
				w.WriteHeader(400)
				return
			}
			defer f.Close()
			if header.Filename != "deploy.zip" || r.FormValue("serviceName") != "服务" || r.FormValue("exePath") != "app.exe" || r.FormValue("onlyCopyFile") != "true" {
				t.Errorf("form fields: %v", r.MultipartForm.Value)
			}
			archive, err := zip.NewReader(f, header.Size)
			if err != nil {
				t.Error(err)
				w.WriteHeader(400)
				return
			}
			want := 2
			if r.FormValue("servicePath") == "three" {
				want = 1
			}
			if len(archive.File) != want {
				t.Errorf("zip entries = %d, want %d", len(archive.File), want)
			}
			for _, entry := range archive.File {
				reader, err := entry.Open()
				if err != nil {
					t.Error(err)
					return
				}
				data, err := io.ReadAll(reader)
				reader.Close()
				info, statErr := os.Stat(filepath.Join(root, entry.Name))
				if err != nil || statErr != nil || entry.Modified.Unix() != info.ModTime().Unix() || entry.Name == "ignore.txt" || contents[entry.Name] != string(data) {
					t.Errorf("bad entry: %s %v %v", entry.Name, err, statErr)
				}
			}
			w.Header().Set("Server-Timing", "unzip;dur=5.23")
		default:
			http.NotFound(w, r)
		}
	}))
	defer agent.Close()
	var targets []model.DeployTarget
	for _, name := range []string{"one", "two", "three"} {
		target := testDeployTarget(t, agent, name)
		target.ServicePath = name
		target.ExePath = "app.exe"
		targets = append(targets, target)
	}
	service := &model.DeployService{ServiceName: "服务", ProjectPath: root, IgnoreFileRegex: `ignore\.txt$`, OnlyCopyFile: true}
	if err := deployRelease(context.Background(), service, targets, ReleaseOptions{UseFastMode: true}, func(s string) { fmt.Fprintln(&log, s) }); err != nil {
		t.Fatal(err)
	}
	for fragment, count := range map[string]int{"复用部署包": 1, "压缩完成": 2, "unzip;dur=5.23": 3, "上传请求写出耗时": 3} {
		if strings.Count(log.String(), fragment) != count {
			t.Errorf("expected %d x %s: %s", count, fragment, log.String())
		}
	}
}

func TestPackageRejectsStaleSourceAndCleansUp(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "test.bin")
	if err := os.WriteFile(path, []byte("original"), 0644); err != nil {
		t.Fatal(err)
	}
	source, err := NewFastDeploySource(root, "")
	if err != nil {
		t.Fatal(err)
	}
	var cache releasePackages
	defer cache.close()
	if _, err := cache.get(source, []dto.CompareFileInfo{{FileRelativePath: "unknown"}}); err == nil {
		t.Fatal("accepted unknown file")
	}
	if _, err := cache.get(source, source.fileInfos); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("updated version"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := cache.get(source, source.fileInfos); err == nil {
		t.Fatal("reused stale package")
	}
	var fresh releasePackages
	defer fresh.close()
	if _, err := fresh.get(source, source.fileInfos); err == nil {
		t.Fatal("packaged changed source")
	}
	cache.close()
	if _, err := os.Stat(cache.dir); !os.IsNotExist(err) {
		t.Fatalf("cache not cleaned up: %v", err)
	}
}

func TestNoFileChangeUsesConditionalRestartOnlyOnAutomaticRelease(t *testing.T) {
	calls := make(chan dto.EnvironmentRequest, 2)
	agent := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/deploy/update-environment" {
			http.NotFound(w, r)
			return
		}
		var req dto.EnvironmentRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
		}
		calls <- req
		fmt.Fprint(w, `{"message":"ok"}`)
	}))
	defer agent.Close()
	target := testDeployTarget(t, agent, "target")
	env := "A=1"
	target.ServiceEnvironment = &env
	if err := deployRelease(context.Background(), &model.DeployService{ProjectPath: t.TempDir(), ServiceName: "test"}, []model.DeployTarget{target}, ReleaseOptions{UseFastMode: true}, func(string) {}); err != nil {
		t.Fatal(err)
	}
	if _, err := SyncEnvironment(context.Background(), target, "test", true); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 2 {
		t.Fatalf("sync count: %d", len(calls))
	}
	auto, manual := <-calls, <-calls
	if !auto.Restart || !auto.RestartIfChanged || !manual.Restart || manual.RestartIfChanged {
		t.Fatal("automatic and explicit restarts must stay distinct")
	}
}
