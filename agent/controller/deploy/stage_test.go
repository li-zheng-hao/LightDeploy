package deploy

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/gofiber/fiber/v2"
	"io"
	"ld_agent/internal/service"
	"mime/multipart"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestStageEndToEnd(t *testing.T) {
	for _, action := range []string{"rollback", "finish", "cancel"} {
		t.Run(action, func(t *testing.T) {
			app := fiber.New()
			app.Post("/prepare", Prepare)
			app.Post("/stage/:action", StageAction)
			root := filepath.Join(t.TempDir(), "live")
			if err := os.Mkdir(root, 0755); err != nil {
				t.Fatal(err)
			}
			live := filepath.Join(root, "app.dll")
			if err := os.WriteFile(live, []byte("old"), 0644); err != nil {
				t.Fatal(err)
			}
			var buf bytes.Buffer
			form := multipart.NewWriter(&buf)
			part, err := form.CreateFormFile("file", "deploy.zip")
			if err != nil {
				t.Fatal(err)
			}
			zw := zip.NewWriter(part)
			for _, name := range []string{"app.dll", "lib/new.txt"} {
				w, err := zw.Create(name)
				if err != nil {
					t.Fatal(err)
				}
				io.WriteString(w, "new")
			}
			if err := zw.Close(); err != nil {
				t.Fatal(err)
			}
			form.WriteField("serviceName", "test")
			form.WriteField("servicePath", root)
			form.WriteField("onlyCopyFile", "true")
			form.Close()
			post := func(url, ct string, body io.Reader) []byte {
				t.Helper()
				r := httptest.NewRequest("POST", url, body)
				r.Header.Set("Content-Type", ct)
				resp, err := app.Test(r, 5000)
				if err != nil {
					t.Fatal(err)
				}
				defer resp.Body.Close()
				data, _ := io.ReadAll(resp.Body)
				if resp.StatusCode != 200 {
					t.Fatalf("%s %d: %s", url, resp.StatusCode, data)
				}
				return data
			}
			var prepared struct{ ID string }
			if err := json.Unmarshal(post("/prepare", form.FormDataContentType(), &buf), &prepared); err != nil || prepared.ID == "" {
				t.Fatal("bad id", err)
			}
			check := func(want string) {
				t.Helper()
				data, err := os.ReadFile(live)
				if err != nil || string(data) != want {
					t.Fatalf("live %s: %s %v", want, data, err)
				}
			}
			check("old")
			run := func(step string) {
				post("/stage/"+step, "application/json", strings.NewReader(fmt.Sprintf(`{"id":%q}`, prepared.ID)))
			}
			if action != "cancel" {
				run("activate")
				check("new")
			}
			run(action)
			if action == "finish" {
				check("new")
			} else {
				check("old")
				if _, err := os.Stat(filepath.Join(root, "lib", "new.txt")); !os.IsNotExist(err) {
					t.Fatal("unexpected new file")
				}
			}
			if entries, _ := os.ReadDir(filepath.Dir(root)); len(entries) != 1 {
				t.Fatal("leftover staging directories", entries)
			}
		})
	}
}

type mockManager struct {
	service.Manager
	starts int
	stops  int
}

func (m *mockManager) IsRunning(string) (bool, error)            { return true, nil }
func (m *mockManager) StopAndWait(context.Context, string) error { m.stops++; return nil }
func (m *mockManager) Start(string) error {
	m.starts++
	if m.starts == 1 {
		return errors.New("new service failed")
	}
	return nil
}
func TestUndoPartialReplaceAndFailedStart(t *testing.T) {
	for _, start := range []bool{false, true} {
		t.Run(fmt.Sprint(start), func(t *testing.T) {
			root := t.TempDir()
			dir := t.TempDir()
			m := &mockManager{}
			s := &stagedRelease{manager: m, dir: dir, root: root, files: []string{"a", "b"}, copyOnly: !start}
			os.Mkdir(filepath.Join(dir, "new"), 0755)
			for _, name := range s.files {
				if err := os.WriteFile(filepath.Join(root, name), []byte("old"), 0644); err != nil {
					t.Fatal(err)
				}
				if start || name == "a" {
					if err := os.WriteFile(filepath.Join(dir, "new", name), []byte("new"), 0644); err != nil {
						t.Fatal(err)
					}
				}
			}
			if err := s.activate(nil, func(string, time.Time) {}); err == nil || s.failed {
				t.Fatal("expected failure with successful undo", err)
			}
			if start && (m.stops != 2 || m.starts != 2) {
				t.Fatal("old service not restored")
			}
			for _, name := range s.files {
				data, err := os.ReadFile(filepath.Join(root, name))
				if err != nil || string(data) != "old" {
					t.Fatalf("not restored: %s %s %v", name, data, err)
				}
			}
		})
	}
}
