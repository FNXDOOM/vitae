// Command vitae-source builds the network source offer from the reviewed
// repository inventory. Run from backend/; only --review changes the manifest.
package main

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/FNXDOOM/vitae/backend/internal/randomid"
)

const manifest = "source-manifest.json"

// Keep the existing [Git mode, SHA-256] format readable by scripts/source.mjs.
type inventory map[string][2]string

var required = []string{
	"LICENSE", "NOTICE.md", "README.md", "Dockerfile", "docker/start.sh",
	"package.json", "yarn.lock", "prisma7.config.ts", "scripts/source.mjs",
	"backend/go.mod", "backend/cmd/vitae-source/main.go", "mobile/pubspec.yaml",
}

func main() {
	review := len(os.Args) == 2 && os.Args[1] == "--review"
	if len(os.Args) != 1 && !review {
		fmt.Fprintln(os.Stderr, "usage: go -C backend run ./cmd/vitae-source [--review]")
		os.Exit(2)
	}
	if err := run("..", review); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(dir string, review bool) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	list := inventory{}
	var approved []byte
	if !review {
		approved, err = read(root, manifest)
		if err != nil {
			return err
		}
		if json.Unmarshal(approved, &list) != nil || list == nil {
			return errors.New("invalid source manifest")
		}
	}
	if _, err := root.Lstat(".git"); err == nil {
		if err := checkIndex(dir, list, review); err != nil {
			return err
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	} else if review {
		return errors.New("source review requires a Git checkout")
	}
	for _, name := range required {
		if _, ok := list[name]; !ok {
			return fmt.Errorf("missing source input: %s", name)
		}
	}
	names := make([]string, 0, len(list))
	for name := range list {
		names = append(names, name)
	}
	sort.Strings(names)
	var archive, notice, license bytes.Buffer
	writer := zip.NewWriter(&archive)
	for _, name := range names {
		entry := list[name]
		if name == manifest || (entry[0] != "100644" && entry[0] != "100755") {
			return fmt.Errorf("invalid source entry: %q", name)
		}
		data, err := read(root, name)
		if err != nil {
			return err
		}
		entry[1] = fmt.Sprintf("%x", sha256.Sum256(data))
		if review {
			list[name] = entry
			continue
		}
		if entry != list[name] {
			return fmt.Errorf("source changed since review: %s", name)
		}
		switch name {
		case "NOTICE.md":
			notice.Write(data)
		case "LICENSE":
			license.Write(data)
		}
		if err := add(writer, name, data, entry[0]); err != nil {
			return err
		}
	}
	var encoded bytes.Buffer
	encoder := json.NewEncoder(&encoded)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(list); err != nil {
		return err
	}
	if review {
		if err := replace(root, manifest, encoded.Bytes()); err != nil {
			return err
		}
		fmt.Println("Review source-manifest.json before committing. No source published.")
		return nil
	}
	// Also reject duplicate keys, extra array elements and noncanonical data.
	if !bytes.Equal(approved, encoded.Bytes()) {
		return errors.New("source manifest does not match the canonical inventory")
	}
	if err := add(writer, manifest, approved, "100644"); err != nil {
		return err
	}
	if err := writer.Close(); err != nil {
		return err
	}
	info, err := root.Lstat("public")
	if err != nil || !info.IsDir() || info.Mode()&fs.ModeSymlink != 0 {
		return errors.New("expected a public directory")
	}
	notice.WriteByte('\n')
	notice.Write(license.Bytes())
	if err := replace(root, "public/vitae-license.txt", notice.Bytes()); err != nil {
		return err
	}
	if err := replace(root, "public/vitae-source.zip", archive.Bytes()); err != nil {
		return err
	}
	fmt.Printf("Vitae source: %d files, SHA-256 %x\n", len(list)+1, sha256.Sum256(archive.Bytes()))
	return nil
}

func checkIndex(dir string, list inventory, review bool) error {
	git := func(args ...string) ([]byte, error) {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		return cmd.Output()
	}
	if untracked, err := git("ls-files", "--others", "--exclude-standard", "-z"); err != nil || len(untracked) != 0 {
		return errors.New("cannot verify a clean source inventory; check Git and review any untracked files")
	}
	if review {
		if _, err := git("diff", "--quiet", "--", ".", ":(exclude)"+manifest); err != nil {
			return errors.New("stage all reviewed source changes first")
		}
	}
	raw, err := git("ls-files", "--stage", "-z")
	if err != nil {
		return err
	}
	count := 0
	for _, line := range strings.Split(string(raw), "\x00") {
		if line == "" {
			continue
		}
		header, name, ok := strings.Cut(line, "\t")
		fields := strings.Fields(header)
		if !ok || len(fields) != 3 || fields[2] != "0" || (fields[0] != "100644" && fields[0] != "100755") {
			return errors.New("unsupported Git entry or unresolved conflict")
		}
		if name == manifest {
			continue
		}
		count++
		if review {
			list[name] = [2]string{fields[0], ""}
		} else if list[name][0] != fields[0] {
			return fmt.Errorf("unreviewed path or permissions: %q", name)
		}
	}
	if count != len(list) {
		return errors.New("source inventory changed")
	}
	return nil
}

var (
	private    = regexp.MustCompile(`(?i)(^|/)(\.git|\.auth|\.ssh|\.next|\.dart_tool|node_modules|\.npmrc|\.netrc|\.env[^/]*|local\.properties|credentials\.json|secrets?\.json|id_rsa|id_ed25519)(/|$)|\.(pem|key|p12|pfx|jks|keystore|log|zip|tar|bak|db|sqlite3?)($|-)`)
	credential = regexp.MustCompile(`-----BEGIN (RSA |EC |OPENSSH )?PRIVATE KEY-----|(github_pat_|gh[pousr]_|sk-|xox[baprs]-)[\w-]{28,}|AKIA[A-Z0-9]{16}|AIza[\w-]{35}`)
)

func read(root *os.Root, name string) ([]byte, error) {
	example := name == ".env.example" || name == "backend/.env.example"
	if !fs.ValidPath(name) || name == "." || strings.ContainsAny(name, ":\\\x00\r\n") || (!example && private.MatchString(name)) {
		return nil, fmt.Errorf("unsafe source path: %q", name)
	}
	for part := name; part != "."; part = path.Dir(part) {
		info, err := root.Lstat(part)
		if err != nil {
			return nil, err
		}
		if info.Mode()&fs.ModeSymlink != 0 || part == name && !info.Mode().IsRegular() {
			return nil, fmt.Errorf("unsafe source file: %q", part)
		}
	}
	data, err := root.ReadFile(name)
	if err != nil {
		return nil, err
	}
	switch strings.ToLower(path.Ext(name)) {
	case ".png", ".gif", ".ico", ".woff2", ".ttf", ".jpg":
		return data, nil
	}
	if !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 || credential.Match(data) {
		return nil, fmt.Errorf("unexpected binary or possible credential: %q", name)
	}
	return bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n")), nil
}

func add(w *zip.Writer, name string, data []byte, mode string) error {
	header := &zip.FileHeader{Name: "vitae/" + name, Method: zip.Deflate, Modified: time.Date(2026, 12, 25, 0, 0, 0, 0, time.UTC)}
	header.SetMode(0644)
	if mode == "100755" {
		header.SetMode(0755)
	}
	file, err := w.CreateHeader(header)
	if err != nil {
		return err
	}
	_, err = file.Write(data)
	return err
}

func replace(root *os.Root, name string, data []byte) error {
	tmp, err := randomid.New(name + ".tmp-")
	if err != nil {
		return err
	}
	file, err := root.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	if err != nil {
		return err
	}
	defer root.Remove(tmp)
	_, err = file.Write(data)
	closeErr := file.Close()
	if err != nil || closeErr != nil {
		return errors.Join(err, closeErr)
	}
	return root.Rename(tmp, name)
}
