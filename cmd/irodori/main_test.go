package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestKeygenDoesNotOverwriteKeys(t *testing.T) {
	d := t.TempDir()
	private := filepath.Join(d, "private.pem")
	public := filepath.Join(d, "public.pem")
	args := []string{"--private", private, "--public", public}
	if err := keygen(args); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(private)
	if err := keygen(args); err == nil {
		t.Fatal("overwrote key")
	}
	after, _ := os.ReadFile(private)
	if string(before) != string(after) {
		t.Fatal("private key changed")
	}
	stat, _ := os.Stat(private)
	if stat.Mode().Perm() != 0600 {
		t.Fatal("unsafe key mode")
	}
}
func TestServeRejectsPublicBind(t *testing.T) {
	if err := serve([]string{"--listen", "0.0.0.0:8080"}); err == nil {
		t.Fatal("public listener accepted")
	}
}

func TestDataDirectoryIsPrivate(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	if err := os.Mkdir(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := ensureDataDir(dir); err != nil {
		t.Fatal(err)
	}
	st, _ := os.Stat(dir)
	if st.Mode().Perm() != 0700 {
		t.Fatalf("mode %o", st.Mode().Perm())
	}
	if err := ensureDataDir("/"); err == nil {
		t.Fatal("accepted root as data dir")
	}
}

func TestDataDirectoryRejectsSymlink(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data")
	if err := os.Symlink(t.TempDir(), path); err != nil {
		t.Fatal(err)
	}
	if err := ensureDataDir(path); err == nil {
		t.Fatal("accepted symlink data directory")
	}
}
