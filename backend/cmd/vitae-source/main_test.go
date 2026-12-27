package main

import (
	"archive/zip"
	"bytes"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestReviewedSource(t *testing.T) {
	dir := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s: %v", args, out, err)
		}
	}
	write := func(name, data string) {
		t.Helper()
		file := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(file), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(data), 0644); err != nil {
			t.Fatal(err)
		}
	}
	load := func(name string) []byte {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	git("init", "--quiet")
	git("config", "core.filemode", "false")
	for _, name := range required {
		write(name, name+"\r\n")
	}
	write("public/example.jpg", "\x00\r\n\xfe")
	write(".gitignore", "/public/vitae-*\n")
	git("add", "-f", ".")
	git("update-index", "--chmod=+x", "docker/start.sh")
	if err := run(dir, true); err != nil {
		t.Fatal(err)
	}
	git("add", manifest)
	if err := run(dir, false); err != nil {
		t.Fatal(err)
	}
	const target = "public/vitae-source.zip"
	first := load(target)
	z, err := zip.NewReader(bytes.NewReader(first), int64(len(first)))
	if err != nil {
		t.Fatal(err)
	}
	if len(z.File) != len(required)+3 {
		t.Fatal("incorrect file count")
	}
	for _, f := range z.File {
		name, ok := strings.CutPrefix(f.Name, "vitae/")
		if !ok || (f.Mode().Perm() == 0755) != (name == "docker/start.sh") {
			t.Fatal(f.Name, f.Mode())
		}
		want := load(name)
		if name != "public/example.jpg" {
			want = bytes.ReplaceAll(want, []byte("\r\n"), []byte("\n"))
		}
		r, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		got, err := io.ReadAll(r)
		r.Close()
		if err != nil || !bytes.Equal(got, want) {
			t.Fatal(name, err)
		}
	}
	if string(load("public/vitae-license.txt")) != "NOTICE.md\n\nLICENSE\n" {
		t.Fatal("wrong license")
	}
	write("untracked.txt", "private")
	if run(dir, false) == nil || run(dir, true) == nil {
		t.Fatal("untracked source accepted")
	}
	if err := os.Remove(filepath.Join(dir, "untracked.txt")); err != nil {
		t.Fatal(err)
	}
	write("README.md", "changed")
	if run(dir, false) == nil || run(dir, true) == nil {
		t.Fatal("unreviewed change accepted")
	}
	if !bytes.Equal(load(target), first) {
		t.Fatal("failed verification damaged previous ZIP")
	}
	write("README.md", "README.md\n")
	if err := os.Rename(filepath.Join(dir, ".git"), filepath.Join(dir, "saved-index")); err != nil {
		t.Fatal(err)
	}
	if run(dir, true) == nil {
		t.Fatal("review accepted without Git")
	}
	if err := run(dir, false); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(load(target), first) {
		t.Fatal("Git-free build differs")
	}
	write("NOTICE.md", "changed")
	if run(dir, false) == nil {
		t.Fatal("Git-free build ignored changed notice")
	}
	write("NOTICE.md", "NOTICE.md\n")
	write(manifest, strings.Replace(string(load(manifest)), "{\n", "{\n  \"LICENSE\": [],\n", 1))
	if run(dir, false) == nil {
		t.Fatal("duplicate manifest key accepted")
	}
}

func TestReviewRejectsUnsafeFiles(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	for _, name := range []string{"a/.env.local", "credentials.json", "key.pem", "folder/.ssh/config", "data.db-wal", "api.sqlite3", "node_modules/file", "a/.env.example"} {
		if err := root.MkdirAll(filepath.Dir(name), 0755); err != nil {
			t.Fatal(err)
		}
		if err := root.WriteFile(name, []byte("private"), 0644); err != nil {
			t.Fatal(err)
		}
		if _, err := read(root, name); err == nil {
			t.Fatal("accepted", name)
		}
	}
	for _, data := range []string{"invalid\x00binary", "\xfe", "sk-" + strings.Repeat("x", 32)} {
		if err := root.WriteFile("text.txt", []byte(data), 0644); err != nil {
			t.Fatal(err)
		}
		if _, err := read(root, "text.txt"); err == nil {
			t.Fatal("unsafe data accepted")
		}
	}
	if err := root.WriteFile(".env.example", []byte("SETTING=\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := read(root, ".env.example"); err != nil {
		t.Fatal(err)
	}
	if err := root.Symlink(".env.example", "link"); err == nil {
		if _, err := read(root, "link"); err == nil {
			t.Fatal("symlink accepted")
		}
	} else {
		t.Log("symlink unavailable", err)
	}
}
