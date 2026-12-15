package service

import (
	"errors"
	"golang.org/x/sys/windows/registry"
	"strings"
	"sync"
)

var environmentMu sync.Mutex

func ApplyEnvironment(name string, desired []string) error {
	if name == "" || strings.ContainsAny(name, "/\\\x00") {
		return errors.New("服务名称无效")
	}
	environmentMu.Lock()
	defer environmentMu.Unlock()
	key, err := registry.OpenKey(registry.LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Services\`+name, registry.QUERY_VALUE|registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer key.Close()
	typ, _, err := key.GetIntegerValue("Type")
	if err != nil || typ&0x10 == 0 {
		return errors.New("仅支持独立进程 Windows 服务")
	}
	return writeEnvironment(key, desired)
}
func writeEnvironment(key registry.Key, desired []string) error {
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
		return err
	}
	managed, err := read(marker)
	if err != nil {
		return err
	}
	if len(managed) == 0 && len(desired) == 0 {
		return nil
	}
	next, keys, err := mergeEnvironment(current, managed, desired)
	if err != nil {
		return err
	}
	if err = write("Environment", next); err != nil {
		return err
	}
	if err = write(marker, keys); err != nil {
		return errors.Join(err, write("Environment", current))
	}
	return nil
}
