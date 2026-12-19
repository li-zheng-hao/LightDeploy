package dto

import (
	"fmt"
	"strings"
)

type EnvironmentRequest struct {
	ServiceName      string  `json:"serviceName"`
	Environment      *string `json:"serviceEnvironment"`
	Restart          bool    `json:"restart"`
	RestartIfChanged bool    `json:"restartIfChanged,omitempty"`
}

func ParseEnvironment(raw string) ([]string, error) {
	var entries []string
	seen := map[string]bool{}
	for i, line := range strings.Split(raw, "\n") {
		line = strings.TrimSuffix(line, "\r")
		if strings.TrimSpace(line) == "" {
			continue
		}
		key, _, ok := strings.Cut(line, "=")
		k := strings.ToUpper(key)
		if !ok || key == "" || strings.TrimSpace(key) != key || strings.ContainsAny(line, "\x00\r") || seen[k] {
			return nil, fmt.Errorf("第 %d 行需要唯一的 KEY=VALUE", i+1)
		}
		seen[k] = true
		entries = append(entries, line)
	}
	return entries, nil
}
