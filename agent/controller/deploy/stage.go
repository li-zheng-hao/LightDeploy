package deploy

import (
	"archive/zip"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"github.com/gofiber/fiber/v2"
	"io"
	"ld_agent/internal/service"
	"ld_shared/dto"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// 只有 Agent 生成的令牌能操作已准备好的临时目录。正式文件按清单逐个替换。
type stagedRelease struct {
	mu                                            sync.Mutex
	name, root, dir, exe                          string
	copyOnly, active, failed, running, envWritten bool
	previous                                      []string
	files                                         []string
	moves                                         []fileMove
	manager                                       service.Manager
	timer                                         *time.Timer
}
type fileMove struct {
	live, backup string
	installed    bool
}

var stages sync.Map
var destinations sync.Map

func stageError(c *fiber.Ctx, err error) error {
	return c.Status(409).JSON(fiber.Map{"message": err.Error()})
}

func Prepare(c *fiber.Ctx) error {
	var req DeployWindowsServiceRequest
	if err := c.BodyParser(&req); err != nil {
		return stageError(c, err)
	}
	if req.ServiceName == "" || req.ServicePath == "" {
		return stageError(c, errors.New("服务名称和目录不能为空"))
	}
	root, err := filepath.Abs(req.ServicePath)
	if err != nil {
		return stageError(c, err)
	}
	if filepath.Dir(root) == root {
		return stageError(c, errors.New("不能向磁盘根目录发布"))
	}
	header, err := c.FormFile("file")
	if err != nil {
		return stageError(c, err)
	}
	file, err := header.Open()
	if err != nil {
		return stageError(c, err)
	}
	defer file.Close()
	archive, err := zip.NewReader(file, header.Size)
	if err != nil {
		return stageError(c, err)
	}
	if err := os.MkdirAll(filepath.Dir(root), 0755); err != nil {
		return stageError(c, err)
	}
	dir, err := os.MkdirTemp(filepath.Dir(root), ".ld-stage-*")
	if err != nil {
		return stageError(c, err)
	}
	s := &stagedRelease{name: strings.Clone(req.ServiceName), root: strings.Clone(root), dir: dir, exe: strings.Clone(req.ExePath), copyOnly: req.OnlyCopyFile, manager: service.NewManager()}
	started := time.Now()
	for _, entry := range archive.File {
		if entry.FileInfo().IsDir() {
			continue
		}
		name := filepath.FromSlash(entry.Name)
		if !filepath.IsLocal(name) || filepath.Clean(name) != name || !entry.Mode().IsRegular() || strings.Contains(name, ":") {
			err = errors.New("无效归档条目")
			break
		}
		if err = extractEntry(entry, filepath.Join(dir, "new", name)); err != nil {
			break
		}
		s.files = append(s.files, name)
	}
	if err != nil {
		os.RemoveAll(dir)
		return stageError(c, err)
	}
	id := rand.Text()
	s.mu.Lock()
	stages.Store(id, s)
	s.timer = time.AfterFunc(2*time.Hour, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if !s.active && !s.failed {
			s.discard(id)
		} else {
			slog.Warn("发布未确认，保留备份等待人工处理", "dir", dir)
		}
	})
	s.mu.Unlock()
	c.Set("Server-Timing", fmt.Sprintf("unzip;dur=%.2f", time.Since(started).Seconds()*1000))
	return c.JSON(fiber.Map{"id": id})
}
func extractEntry(entry *zip.File, path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	src, err := entry.Open()
	if err != nil {
		return err
	}
	defer src.Close()
	dst, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	if err != nil {
		return err
	}
	_, err = io.Copy(dst, src)
	if err = errors.Join(err, dst.Close()); err != nil {
		return err
	}
	return os.Chtimes(path, entry.Modified, entry.Modified)
}
func (s *stagedRelease) discard(id string) {
	stages.Delete(id)
	s.timer.Stop()
	destinations.CompareAndDelete(strings.ToLower(s.root), s)
	if err := os.RemoveAll(s.dir); err != nil {
		slog.Warn("清理暂存目录失败", "error", err)
	}
}
func StageAction(c *fiber.Ctx) error {
	var req struct {
		ID          string  `json:"id"`
		Environment *string `json:"environment"`
	}
	if err := c.BodyParser(&req); err != nil {
		return stageError(c, err)
	}
	v, ok := stages.Load(req.ID)
	if !ok {
		return c.SendStatus(404)
	}
	s := v.(*stagedRelease)
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := stages.Load(req.ID); !ok {
		return c.SendStatus(404)
	}
	if s.failed {
		return stageError(c, fmt.Errorf("回滚失败，保留备份 %s", s.dir))
	}
	switch c.Params("action") {
	case "activate":
		if s.active {
			return c.SendStatus(200)
		}
		if _, busy := destinations.LoadOrStore(strings.ToLower(s.root), s); busy {
			return stageError(c, errors.New("目标目录正在发布"))
		}
		var timing []string
		err := s.activate(req.Environment, func(label string, start time.Time) {
			timing = append(timing, fmt.Sprintf("%s;dur=%.2f", label, time.Since(start).Seconds()*1000))
		})
		c.Set("Server-Timing", strings.Join(timing, ", "))
		if err != nil {
			if !s.failed {
				destinations.CompareAndDelete(strings.ToLower(s.root), s)
			}
			return stageError(c, err)
		}
	case "rollback":
		if s.active {
			if err := s.undo(true); err != nil {
				return stageError(c, err)
			}
		}
		s.discard(req.ID)
	case "finish":
		if !s.active {
			return stageError(c, errors.New("尚未切换"))
		}
		s.discard(req.ID)
	case "cancel":
		if s.active {
			return stageError(c, errors.New("不能删除未确认的备份"))
		}
		s.discard(req.ID)
	default:
		return c.SendStatus(404)
	}
	return c.SendStatus(200)
}
func (s *stagedRelease) stop() error {
	ctx, cancel := context.WithTimeout(context.Background(), deploymentStepTimeout)
	defer cancel()
	return s.manager.StopAndWait(ctx, s.name)
}
func (s *stagedRelease) activate(env *string, record func(string, time.Time)) (err error) {
	var desired []string
	if !s.copyOnly {
		if env != nil {
			desired, err = dto.ParseEnvironment(*env)
			if err != nil {
				return err
			}
			s.previous, err = service.SnapshotManaged(s.name)
			if err != nil {
				return err
			}
		}
		s.running, err = s.manager.IsRunning(s.name)
		if err != nil {
			return err
		}
		start := time.Now()
		err = s.stop()
		record("stop", start)
		if err != nil {
			return err
		}
	}
	attemptedStart := false
	defer func() {
		if err != nil {
			err = errors.Join(err, s.undo(attemptedStart))
		}
	}()
	if !s.copyOnly && env != nil {
		if _, err = service.ApplyEnvironment(s.name, desired); err != nil {
			return err
		}
		s.envWritten = true
	}
	start := time.Now()
	for _, name := range s.files {
		if err = s.replace(name); err != nil {
			return err
		}
	}
	record("replace", start)
	if s.exe != "" && !s.copyOnly {
		if err = service.EnsureExecutable(s.exe); err != nil {
			return err
		}
	}
	if !s.copyOnly {
		start = time.Now()
		attemptedStart = true
		err = s.manager.Start(s.name)
		record("start", start)
		if err != nil {
			return err
		}
	}
	s.active = true
	return nil
}
func (s *stagedRelease) replace(name string) error {
	live := filepath.Join(s.root, name)
	old := filepath.Join(s.dir, "old", name)
	for dir := filepath.Dir(live); ; dir = filepath.Dir(dir) {
		info, err := os.Lstat(dir)
		if err == nil && !info.IsDir() {
			return fmt.Errorf("目标目录异常: %s", dir)
		}
		if err != nil && !os.IsNotExist(err) {
			return err
		}
		if filepath.Clean(dir) == filepath.Clean(s.root) || filepath.Dir(dir) == dir {
			break
		}
	}
	if err := os.MkdirAll(filepath.Dir(live), 0755); err != nil {
		return err
	}
	move := fileMove{live: live}
	if info, err := os.Lstat(live); err == nil {
		if !info.Mode().IsRegular() {
			return fmt.Errorf("目标不是普通文件: %s", name)
		}
		if err := os.MkdirAll(filepath.Dir(old), 0755); err != nil {
			return err
		}
		if err := os.Rename(live, old); err != nil {
			return err
		}
		move.backup = old
	} else if !os.IsNotExist(err) {
		return err
	}
	s.moves = append(s.moves, move)
	if err := os.Rename(filepath.Join(s.dir, "new", name), live); err != nil {
		return err
	}
	s.moves[len(s.moves)-1].installed = true
	return nil
}
func (s *stagedRelease) undo(stop bool) (err error) {
	defer func() {
		if err != nil {
			s.failed = true
			err = fmt.Errorf("回滚失败，保留备份 %s: %w", s.dir, err)
		}
	}()
	if stop && !s.copyOnly {
		if err = s.stop(); err != nil {
			return err
		}
	}
	for i := len(s.moves) - 1; i >= 0; i-- {
		m := s.moves[i]
		if m.installed {
			if e := os.Remove(m.live); e != nil && !os.IsNotExist(e) {
				err = errors.Join(err, e)
				continue
			}
		}
		if m.backup != "" {
			err = errors.Join(err, os.Rename(m.backup, m.live))
		}
	}
	if s.envWritten {
		_, e := service.ApplyEnvironment(s.name, s.previous)
		err = errors.Join(err, e)
	}
	if err == nil && s.running {
		err = s.manager.Start(s.name)
	}
	if err == nil {
		s.active = false
	}
	return err
}
