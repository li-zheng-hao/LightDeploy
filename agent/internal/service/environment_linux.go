package service

import "errors"

func ApplyEnvironment(name string, desired []string) (bool, error) {
	return false, errors.New("仅支持 Windows 服务")
}

func SnapshotManaged(string) ([]string, error) { return nil, errors.New("仅支持 Windows 服务") }
