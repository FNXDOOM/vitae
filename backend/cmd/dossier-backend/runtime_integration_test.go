//go:build integration

package main

import (
	"context"
	"crypto/x509"
	"encoding/pem"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Build in the development checkout, then run the release binary with only
// packaged assets, a synthetic SQLite installation and an empty executable path.
func TestStandalonePackagedRuntime(t *testing.T) {
	if os.Getenv("DOSSIER_TEST_PACKAGED_RUNTIME") != "1" {
		t.Skip("requires the live Flutter web release and reviewed source ZIP")
	}
	dir := t.TempDir()
	root := filepath.Join("..", "..", "..")
	exe := filepath.Join(dir, "vitae.exe")
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()
	if output, err := exec.CommandContext(ctx, "go", "build", "-o", exe, ".").CombinedOutput(); err != nil {
		t.Fatalf("build: %v %s", err, output)
	}
	if err := os.CopyFS(filepath.Join(dir, "web"), os.DirFS(filepath.Join(root, "mobile", "build", "web"))); err != nil {
		t.Fatal(err)
	}
	write := func(name string, data []byte) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	archive, err := os.ReadFile(filepath.Join(root, "public", "vitae-source.zip"))
	if err != nil {
		t.Fatal(err)
	}
	write("source.zip", archive)
	// Reuse the local test server's trust store and synthetic certificate.
	fixture := httptest.NewTLSServer(http.NotFoundHandler())
	defer fixture.Close()
	cert := fixture.TLS.Certificates[0]
	key, err := x509.MarshalPKCS8PrivateKey(cert.PrivateKey)
	if err != nil {
		t.Fatal(err)
	}
	write("cert.pem", pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Certificate[0]}))
	write("key.pem", pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: key}))
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	address := ln.Addr().String()
	env := []string{
		"PATH=" + dir, "TEMP=" + dir, "TMP=" + dir, "HOME=" + dir,
		"DATABASE_URL=file:runtime.db", "DOSSIER_GO_STANDALONE=true",
		"DOSSIER_GO_TLS_CERT=cert.pem", "DOSSIER_GO_TLS_KEY=key.pem",
		"DOSSIER_GO_ADDR=" + address, "DOSSIER_GO_FLUTTER_DIR=" + filepath.Join(dir, "web"),
		"DOSSIER_GO_SOURCE_ARCHIVE=" + filepath.Join(dir, "source.zip"),
		"DOSSIER_SECRET=isolated-test-only-0123456789abcdef",
	}
	command := func(args ...string) *exec.Cmd {
		cmd := exec.CommandContext(ctx, exe, args...)
		cmd.Dir, cmd.Env = dir, env
		return cmd
	}
	const password = "synthetic runtime test only"
	hash := command("hash-password")
	hash.Stdin = strings.NewReader(password + "\n")
	encoded, err := hash.Output()
	if err != nil {
		t.Fatal("hash-password", err)
	}
	env = append(env, "DOSSIER_PASSWORD="+strings.TrimSpace(string(encoded)))
	if out, err := command("init-db").CombinedOutput(); err != nil {
		t.Fatalf("init-db: %v %s", err, out)
	}
	if err := command("init-db").Run(); err == nil {
		t.Fatal("reinitialized populated database")
	}
	badTLS := command()
	badTLS.Env = append(append([]string{}, env...), "DOSSIER_GO_TLS_CERT=key.pem")
	if out, err := badTLS.CombinedOutput(); err == nil || !strings.Contains(string(out), "load TLS certificate") {
		t.Fatalf("invalid certificate: %v %s", err, out)
	}
	if out, err := command().CombinedOutput(); err == nil || !strings.Contains(string(out), "bind http") {
		t.Fatalf("occupied listener: %v %s", err, out)
	}
	if err := ln.Close(); err != nil {
		t.Fatal(err)
	}
	cmd := command()
	var logs strings.Builder
	cmd.Stdout, cmd.Stderr = &logs, &logs
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		if t.Failed() {
			t.Log(logs.String())
		}
	}()
	client := fixture.Client()
	client.Timeout = 5 * time.Second
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	origin := "https://" + address
	deadline := time.Now().Add(15 * time.Second)
	for {
		health, err := client.Get(origin + "/api/health")
		if err == nil {
			health.Body.Close()
			if health.StatusCode != 200 {
				t.Fatal(health.Status)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("health", err)
		}
		time.Sleep(100 * time.Millisecond)
	}
	login, err := http.NewRequest("POST", origin+"/login", strings.NewReader(url.Values{"password": {password}}.Encode()))
	if err != nil {
		t.Fatal(err)
	}
	login.Header.Set("Origin", origin)
	login.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := client.Do(login)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 303 || len(res.Cookies()) == 0 {
		t.Fatal("login", res.Status)
	}
	for _, path := range []string{"/", "/api/browser/v1/session", "/flutter_bootstrap.js", "/main.dart.js", "/vitae-source.zip", "/vitae-license.txt"} {
		req, err := http.NewRequest("GET", origin+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Origin", origin)
		for _, cookie := range res.Cookies() {
			req.AddCookie(cookie)
		}
		response, err := client.Do(req)
		if err != nil {
			t.Fatal(path, err)
		}
		n, err := io.Copy(io.Discard, response.Body)
		response.Body.Close()
		if err != nil || response.StatusCode != 200 || n == 0 || path == "/vitae-source.zip" && n != int64(len(archive)) {
			t.Fatalf("%s: %s %d bytes, %v", path, response.Status, n, err)
		}
	}
}
