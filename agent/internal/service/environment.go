package service

import (
	"errors"
	"strings"
)

func mergeEnvironment(current, managed, desired []string) ([]string, []string, error) {
	owned := map[string]bool{}
	manual := map[string]bool{}
	for _, key := range managed {
		owned[strings.ToUpper(key)] = true
	}
	var result, keys []string
	for _, entry := range current {
		key, _, _ := strings.Cut(entry, "=")
		k := strings.ToUpper(key)
		if !owned[k] {
			manual[k] = true
			result = append(result, entry)
		}
	}
	for _, entry := range desired {
		key, _, _ := strings.Cut(entry, "=")
		if manual[strings.ToUpper(key)] {
			return nil, nil, errors.New("与手工设置的服务环境变量重名，请先处理冲突")
		}
		keys = append(keys, key)
	}
	return append(result, desired...), keys, nil
}
