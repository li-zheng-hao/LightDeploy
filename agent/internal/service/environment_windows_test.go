package service

import (
	"golang.org/x/sys/windows/registry"
	"slices"
	"testing"
)

type fakeEnvironmentKey struct {
	values  map[string][]string
	pending uint32
	writes  int
}

func (k *fakeEnvironmentKey) GetStringsValue(name string) ([]string, uint32, error) {
	return k.values[name], 0, nil
}
func (k *fakeEnvironmentKey) SetStringsValue(name string, values []string) error {
	k.writes++
	k.values[name] = values
	return nil
}
func (k *fakeEnvironmentKey) DeleteValue(name string) error {
	k.writes++
	delete(k.values, name)
	return nil
}
func (k *fakeEnvironmentKey) GetIntegerValue(name string) (uint64, uint32, error) {
	if k.pending == 0 {
		return 0, 0, registry.ErrNotExist
	}
	return uint64(k.pending), 0, nil
}
func (k *fakeEnvironmentKey) SetDWordValue(name string, value uint32) error {
	k.writes++
	k.pending = value
	return nil
}

func TestEnvironmentRestartTracksEffectiveChangesAndPendingStart(t *testing.T) {
	key := &fakeEnvironmentKey{values: map[string][]string{"Environment": {"Manual=keep", "Job=true", "URL=a=b"}, "LightDeployEnvironmentKeys": {"Job", "URL"}}}
	check := func(desired []string, want bool) {
		t.Helper()
		got, err := writeEnvironment(key, desired)
		if err != nil || got != want {
			t.Fatalf("restart = %t, want %t: %v", got, want, err)
		}
	}
	check([]string{"URL=a=b", "JOB=true"}, false)
	if key.writes != 0 {
		t.Fatal("rewrote unchanged variables")
	}
	desired := []string{"Job=True", "URL=a=b"}
	check(desired, true)
	if key.pending != 1 {
		t.Fatal("missing pending restart")
	}
	writes := key.writes
	check(desired, true) // previous start did not complete
	if key.writes != writes {
		t.Fatal("retry rewrote registry")
	}
	key.pending = 0
	check(desired, false)
	check(nil, true)
	if !slices.Equal(key.values["Environment"], []string{"Manual=keep"}) {
		t.Fatal("manual setting changed")
	}
}
