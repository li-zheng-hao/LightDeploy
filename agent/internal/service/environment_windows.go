package service

import (
	"errors"
	"golang.org/x/sys/windows/registry"
	"slices"
	"strings"
	"sync"
)

var environmentMu sync.Mutex

const pendingField = "LightDeployEnvironmentPending"

// 返回是否仍需重启。写入后即使部署中断，下一次快速发布也能重试。
func ApplyEnvironment(name string, desired []string) (bool, error) {
	if name == "" || strings.ContainsAny(name, "/\\\x00") {
		return false, errors.New("服务名称无效")
	}
	environmentMu.Lock()
	defer environmentMu.Unlock()
	key, err := registry.OpenKey(registry.LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Services\`+name, registry.QUERY_VALUE|registry.SET_VALUE)
	if err != nil {
		return false, err
	}
	defer key.Close()
	typ, _, err := key.GetIntegerValue("Type")
	if err != nil || typ&0x10 == 0 {
		return false, errors.New("仅支持独立进程 Windows 服务")
	}
	return writeEnvironment(key, desired)
}

type environmentKey interface {
	GetStringsValue(string) ([]string, uint32, error)
	SetStringsValue(string, []string) error
	DeleteValue(string) error
	GetIntegerValue(string) (uint64, uint32, error)
	SetDWordValue(string, uint32) error
}

func writeEnvironment(key environmentKey, desired []string) (bool, error) {
	const marker = "LightDeployEnvironmentKeys"
	read := func(field string) ([]string, error) {
		values, _, err := key.GetStringsValue(field)
		if errors.Is(err, registry.ErrNotExist) {
			return nil, nil
		}
		return values, err
	}
	write := func(field string, values []string) error {
		if len(values) > 0 {
			return key.SetStringsValue(field, values)
		}
		err := key.DeleteValue(field)
		if errors.Is(err, registry.ErrNotExist) {
			return nil
		}
		return err
	}
	current, err := read("Environment")
	if err != nil {
		return false, err
	}
	managed, err := read(marker)
	if err != nil {
		return false, err
	}
	pending, _, err := key.GetIntegerValue(pendingField)
	if err != nil && !errors.Is(err, registry.ErrNotExist) {
		return false, err
	}
	next, keys, err := mergeEnvironment(current, managed, desired)
	if err != nil {
		return false, err
	}
	changed := !sameEnvironment(current, next)
	if !changed && sameEnvironment(managed, keys) {
		return pending != 0, nil
	}
	if changed {
		if pending == 0 {
			if err := key.SetDWordValue(pendingField, 1); err != nil {
				return false, err
			}
		}
		if err := write("Environment", next); err != nil {
			return false, err
		}
	}
	if err := write(marker, keys); err != nil {
		if changed {
			err = errors.Join(err, write("Environment", current))
		}
		return false, err
	}
	return changed || pending != 0, nil
}

// Windows 变量名不区分大小写，值区分大小写，行顺序不影响生效内容。
func sameEnvironment(a, b []string) bool {
	normalize := func(items []string) []string {
		out := make([]string, len(items))
		for i, item := range items {
			name, value, hasValue := strings.Cut(item, "=")
			out[i] = strings.ToUpper(name)
			if hasValue {
				out[i] += "=" + value
			}
		}
		slices.Sort(out)
		return out
	}
	return slices.Equal(normalize(a), normalize(b))
}

// 只在启动成功后清除，避免将写入成功误认为已生效。
func clearEnvironmentPending(name string) error {
	key, err := registry.OpenKey(registry.LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Services\`+name, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer key.Close()
	if err := key.DeleteValue(pendingField); !errors.Is(err, registry.ErrNotExist) {
		return err
	}
	return nil
}

// SnapshotManaged 只保存本工具托管的键，回滚时保留手工配置。
func SnapshotManaged(name string) ([]string, error) {
	if name == "" || strings.ContainsAny(name, "/\\\x00") {
		return nil, errors.New("服务名称无效")
	}
	environmentMu.Lock()
	defer environmentMu.Unlock()
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Services\`+name, registry.QUERY_VALUE)
	if err != nil {
		return nil, err
	}
	defer k.Close()
	keys, _, err := k.GetStringsValue("LightDeployEnvironmentKeys")
	if errors.Is(err, registry.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	values, _, err := k.GetStringsValue("Environment")
	if errors.Is(err, registry.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var result []string
	for _, v := range values {
		name, _, _ := strings.Cut(v, "=")
		for _, key := range keys {
			if strings.EqualFold(name, key) {
				result = append(result, v)
				break
			}
		}
	}
	return result, nil
}
