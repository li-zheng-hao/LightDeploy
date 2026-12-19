package deploy

import (
	"context"
	"fmt"
	"ld_server/model"
	"ld_shared/dto"
	"ld_shared/filehash"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

var sourceFileHashes = filehash.NewCache(10000)

// FastDeploySource 在一次发布中共用源文件清单和按需计算的哈希。
type FastDeploySource struct {
	sourceDir   string
	fileInfos   []dto.CompareFileInfo
	files       map[string]dto.CompareFileInfo
	hashes      *filehash.Cache
	sendMessage func(string)
}

func NewFastDeploySource(sourceDir, ignoreFileRegex string, senders ...func(string)) (*FastDeploySource, error) {
	fileInfos, err := CollectSourceFileInfos(sourceDir, ignoreFileRegex)
	if err != nil {
		return nil, fmt.Errorf("收集文件信息失败: %w", err)
	}
	files := make(map[string]dto.CompareFileInfo, len(fileInfos))
	for _, info := range fileInfos {
		files[info.FileRelativePath] = info
	}
	return &FastDeploySource{
		sourceDir:   sourceDir,
		fileInfos:   fileInfos,
		files:       files,
		hashes:      sourceFileHashes,
		sendMessage: deployLogger(senders),
	}, nil
}

func (s *FastDeploySource) CompareWithTarget(target model.DeployTarget) (*dto.CompareFilesResponse, error) {
	return s.compareWithTarget(context.Background(), target)
}

func (s *FastDeploySource) compareWithTarget(ctx context.Context, target model.DeployTarget) (*dto.CompareFilesResponse, error) {
	if len(s.fileInfos) == 0 {
		return &dto.CompareFilesResponse{}, nil
	}
	// 第一轮只发送元数据，不计算或传输内容哈希。
	result, err := compareFilesWithTarget(ctx, target, s.fileInfos)
	if err != nil {
		return nil, err
	}
	if !result.SupportsContentHash {
		s.sendMessage(fmt.Sprintf("目标机器 %s 的 agent 不支持内容校验，使用原有大小和时间比较；升级 agent 后可避免时间变化导致的重复复制", target.Host))
		return result, nil
	}
	if len(result.HashRequiredFileInfos) == 0 {
		return result, nil
	}

	// 只为目标端需要确认的文件计算哈希；后续目标通过缓存复用。
	start := time.Now()
	fileInfos := make([]dto.CompareFileInfo, len(result.HashRequiredFileInfos))
	err = filehash.Parallel(len(fileInfos), func(i int) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		requested := result.HashRequiredFileInfos[i]
		info, ok := s.files[requested.FileRelativePath]
		if !ok {
			return fmt.Errorf("目标机器请求校验未知文件: %s", requested.FileRelativePath)
		}
		path := filepath.Join(s.sourceDir, info.FileRelativePath)
		if err := validateSourceFile(path, info); err != nil {
			return err
		}
		hash, err := s.hashes.Hash(path)
		if err != nil {
			return fmt.Errorf("计算源文件哈希失败 %s: %w", info.FileRelativePath, err)
		}
		if err := validateSourceFile(path, info); err != nil {
			return err
		}
		info.ContentHash = hash
		fileInfos[i] = info
		return nil
	})
	if err != nil {
		return nil, err
	}
	hashResult, err := compareFilesWithTarget(ctx, target, fileInfos)
	s.sendMessage(fmt.Sprintf("%s 内容校验（含二次比较）%d 个文件，耗时 %s", target.Host, len(fileInfos), elapsed(start)))
	if err != nil {
		return nil, err
	}
	if !hashResult.SupportsContentHash || len(hashResult.HashRequiredFileInfos) != 0 {
		return nil, fmt.Errorf("目标机器 %s 未完成文件内容校验", target.Host)
	}
	result.FileInfos = append(result.FileInfos, hashResult.FileInfos...)
	result.HashRequiredFileInfos = nil
	return result, nil
}

func validateSourceFile(path string, expected dto.CompareFileInfo) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() != expected.FileSize || info.ModTime().UnixNano() != expected.ModifyTimeNano {
		return fmt.Errorf("收集文件信息后源文件发生变化，请重试发布: %s", expected.FileRelativePath)
	}
	return nil
}

// 作用域限定在一次发布内，调用方串行访问。每个路径只指向本次扫描的一个版本。
type releasePackages struct {
	dir   string
	paths map[string]string
}

func (p *releasePackages) close() {
	if p.dir != "" {
		os.RemoveAll(p.dir)
	}
}

func (p *releasePackages) get(s *FastDeploySource, changes []dto.CompareFileInfo) (string, error) {
	names := make([]string, 0, len(changes))
	for _, change := range changes {
		names = append(names, change.FileRelativePath)
	}
	sort.Strings(names)
	key := strings.Join(names, "\x00")
	path, hit := p.paths[key]
	files := make([]dto.CompareFileInfo, 0, len(names))
	for i, name := range names {
		file, ok := s.files[name]
		if !ok || (i > 0 && names[i-1] == name) {
			return "", fmt.Errorf("目标返回未知或重复文件: %s", name)
		}
		if hit {
			if err := validateSourceFile(filepath.Join(s.sourceDir, name), file); err != nil {
				return "", err
			}
		}
		files = append(files, file)
	}
	if hit {
		s.sendMessage(fmt.Sprintf("复用部署包：%d 个文件", len(files)))
		return path, nil
	}
	if p.dir == "" {
		dir, err := os.MkdirTemp("", "ld-fast-*")
		if err != nil {
			return "", err
		}
		p.dir = dir
		p.paths = make(map[string]string)
	}
	path = filepath.Join(p.dir, fmt.Sprintf("%d.zip", len(p.paths)))
	if err := buildPackage(s.sourceDir, path, files, s.sendMessage); err != nil {
		return "", err
	}
	p.paths[key] = path
	return path, nil
}
