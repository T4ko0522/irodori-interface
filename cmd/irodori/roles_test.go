package main

import (
	"encoding/json"
	"github.com/T4ko0522/irodori-interface/internal/auth"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func TestKeysCLIStoresAndListsRoles(t *testing.T) {
	dir := t.TempDir()
	public := filepath.Join(dir, "public.pem")
	if err := keygen([]string{"--private", filepath.Join(dir, "private.pem"), "--public", public}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		id    string
		extra []string
	}{{"admin", nil}, {"generator", []string{"--role", "generation"}}} {
		args := []string{"add", "--data-dir", dir, "--id", tc.id, "--name", tc.id, "--public", public}
		if err := keys(append(args, tc.extra...)); err != nil {
			t.Fatal(err)
		}
	}
	if err := keys([]string{"add", "--data-dir", dir, "--id", "bad", "--name", "bad", "--public", public, "--role", "unknown"}); err == nil {
		t.Fatal("accepted invalid role")
	}
	before := os.Stdout
	read, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = write
	err = keys([]string{"list", "--data-dir", dir})
	os.Stdout = before
	write.Close()
	b, readErr := io.ReadAll(read)
	read.Close()
	if err != nil || readErr != nil {
		t.Fatalf("list: %v %v", err, readErr)
	}
	var got []auth.Key
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Role != auth.RoleAdmin || got[1].Role != auth.RoleGeneration {
		t.Fatalf("roles: %s", b)
	}
}
