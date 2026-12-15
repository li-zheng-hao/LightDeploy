package service

import "errors"

func ApplyEnvironment(name string, desired []string) error {
	return errors.New("仅支持 Windows 服务")
}
