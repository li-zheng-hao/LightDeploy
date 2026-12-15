package service

import (
	"ld_shared/dto"
	"slices"
	"testing"
)

func TestManagedEnvironment(t *testing.T) {
	for _, bad := range []string{"=x", "bad", "A=1\na=2", "A=\x00"} {
		if _, err := dto.ParseEnvironment(bad); err == nil {
			t.Fatal("accepted invalid variable")
		}
	}
	vars, err := dto.ParseEnvironment("Job=false\r\nURL=a=b\n")
	if err != nil {
		t.Fatal(err)
	}
	got, keys, err := mergeEnvironment([]string{"Manual=1", "JOB=true", "Old=2"}, []string{"job", "OLD"}, vars)
	if err != nil || !slices.Equal(got, []string{"Manual=1", "Job=false", "URL=a=b"}) {
		t.Fatal(got, err)
	}
	cleared, _, err := mergeEnvironment(got, keys, nil)
	if err != nil || !slices.Equal(cleared, []string{"Manual=1"}) {
		t.Fatal(cleared, err)
	}
	if _, _, err := mergeEnvironment([]string{"job=manual"}, nil, vars); err == nil {
		t.Fatal("overwrote manual setting")
	}
}
