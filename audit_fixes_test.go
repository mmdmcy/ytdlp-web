package main

import (
	"context"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCleanupDownloadsEnforcesContainmentAndStoreCommit(t *testing.T) {
	a := testApp(t, false)
	oldTime := rfc3339(time.Now().Add(-2 * time.Hour))

	// 1. Outside downloadDir (e.g., imported cache or moved download root).
	outsideDir := filepath.Join(t.TempDir(), "outside-job")
	os.MkdirAll(outsideDir, 0o755)
	outsideFile := filepath.Join(outsideDir, "keep.mp4")
	os.WriteFile(outsideFile, []byte("keep"), 0o644)

	// 2. File directly inside downloadDir (parent == downloadDir).
	directFile := filepath.Join(a.config.downloadDir, "direct.mp4")
	os.WriteFile(directFile, []byte("keep"), 0o644)

	// 3. Symlinked job dir pointing outside downloadDir.
	symlinkTarget := filepath.Join(t.TempDir(), "sym-target")
	os.MkdirAll(symlinkTarget, 0o755)
	symlinkTargetFile := filepath.Join(symlinkTarget, "keep.mp4")
	os.WriteFile(symlinkTargetFile, []byte("keep"), 0o644)
	symlinkDir := filepath.Join(a.config.downloadDir, "symjob")
	if err := os.Symlink(symlinkTarget, symlinkDir); err != nil {
		t.Fatal(err)
	}

	// 4. Symlinked job dir pointing to another job inside downloadDir.
	otherJobDir := filepath.Join(a.config.downloadDir, "otherjob")
	os.MkdirAll(otherJobDir, 0o755)
	otherJobFile := filepath.Join(otherJobDir, "keep.mp4")
	os.WriteFile(otherJobFile, []byte("keep"), 0o644)
	sameRootSymDir := filepath.Join(a.config.downloadDir, "symother")
	if err := os.Symlink(otherJobDir, sameRootSymDir); err != nil {
		t.Fatal(err)
	}

	// 5. Valid job subdir inside downloadDir.
	validDir := filepath.Join(a.config.downloadDir, "validjob")
	os.MkdirAll(validDir, 0o755)
	validFile := filepath.Join(validDir, "old.mp4")
	os.WriteFile(validFile, []byte("gone"), 0o644)

	if err := a.store.update(func(d *storeData) error {
		d.DownloadCache = append(d.DownloadCache,
			cacheEntry{CacheKey: "youtube:outside", FilePath: outsideFile, Filename: "keep.mp4", CreatedAt: oldTime},
			cacheEntry{CacheKey: "youtube:direct", FilePath: directFile, Filename: "direct.mp4", CreatedAt: oldTime},
			cacheEntry{CacheKey: "youtube:symlink", FilePath: filepath.Join(symlinkDir, "keep.mp4"), Filename: "keep.mp4", CreatedAt: oldTime},
			cacheEntry{CacheKey: "youtube:same-root-symlink", FilePath: filepath.Join(sameRootSymDir, "keep.mp4"), Filename: "keep.mp4", CreatedAt: oldTime},
			cacheEntry{CacheKey: "youtube:valid", FilePath: validFile, Filename: "old.mp4", CreatedAt: oldTime},
		)
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	a.cleanupDownloads()

	if _, err := os.Stat(outsideFile); err != nil {
		t.Fatalf("outside file was deleted: %v", err)
	}
	if _, err := os.Stat(directFile); err != nil {
		t.Fatalf("file directly in downloadDir was deleted: %v", err)
	}
	if _, err := os.Stat(symlinkTargetFile); err != nil {
		t.Fatalf("symlink target file was deleted: %v", err)
	}
	if _, err := os.Stat(otherJobFile); err != nil {
		t.Fatalf("same-root symlink target job file was deleted: %v", err)
	}
	if _, err := os.Stat(validDir); !os.IsNotExist(err) {
		t.Fatalf("expired job subdir should be removed, err=%v", err)
	}
	if len(a.store.data.DownloadCache) != 0 {
		t.Fatalf("expected expired cache entries removed, got %+v", a.store.data.DownloadCache)
	}
}

func TestCleanupDownloadsDoesNotDeleteWhenStoreCommitFails(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	a := testApp(t, false)
	validDir := filepath.Join(a.config.downloadDir, "keepjob")
	os.MkdirAll(validDir, 0o755)
	validFile := filepath.Join(validDir, "old.mp4")
	os.WriteFile(validFile, []byte("keep"), 0o644)
	if err := a.store.update(func(d *storeData) error {
		d.DownloadCache = append(d.DownloadCache, cacheEntry{
			CacheKey: "youtube:keep", FilePath: validFile, Filename: "old.mp4", CreatedAt: rfc3339(time.Now().Add(-2 * time.Hour)),
		})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	storeDir := filepath.Dir(a.store.path)
	if err := os.Chmod(storeDir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(storeDir, 0o700) })

	a.cleanupDownloads()

	if _, err := os.Stat(validFile); err != nil {
		t.Fatalf("file was deleted despite store update failure: %v", err)
	}
}

func TestLogoutReportsErrorWhenSessionDeletionFails(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	a := testApp(t, false)
	cookie := sessionCookieFrom(t, call(a, "POST", "/login", formType, "password=secret"))
	storeDir := filepath.Dir(a.store.path)
	if err := os.Chmod(storeDir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(storeDir, 0o700) })

	res := call(a, "POST", "/logout", "", "", "Cookie", cookie)
	if res.status != http.StatusInternalServerError {
		t.Fatalf("expected 500 on logout store failure, got %d %q", res.status, res.body)
	}
	if len(res.header.Values("Set-Cookie")) != 0 {
		t.Fatalf("cookie should not be cleared when deletion fails: %v", res.header.Values("Set-Cookie"))
	}
	if len(a.store.data.Sessions) != 1 {
		t.Fatalf("session should remain in store after failed delete, got %d", len(a.store.data.Sessions))
	}
}

func TestOIDCCallbackReturns500OnStoreFailure(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	a := testApp(t, true)
	if err := a.storePendingFlow("state-1", "flow-1", "nonce-1", "verifier-1", time.Now().Unix()); err != nil {
		t.Fatal(err)
	}
	storeDir := filepath.Dir(a.store.path)
	if err := os.Chmod(storeDir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(storeDir, 0o700) })

	res := call(a, "GET", "/auth/oidc/callback?code=c1&state=state-1", "", "", "Cookie", flowCookie+"=flow-1")
	if res.status != http.StatusInternalServerError {
		t.Fatalf("expected 500 on callback store failure, got %d %q", res.status, res.body)
	}
}

func TestServeUntilSignalWaitsForActiveHandler(t *testing.T) {
	entered := make(chan struct{})
	release := make(chan struct{})
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(entered)
		<-release
		io.WriteString(w, "ok")
	})}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- serveUntilSignal(ctx, srv, ln) }()

	respCh := make(chan *http.Response, 1)
	errCh := make(chan error, 1)
	go func() {
		resp, err := http.Get("http://" + ln.Addr().String() + "/")
		if err != nil {
			errCh <- err
			return
		}
		respCh <- resp
	}()

	<-entered
	cancel()
	select {
	case err := <-done:
		t.Fatalf("serveUntilSignal returned before active handler completed: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	close(release)

	select {
	case err := <-errCh:
		t.Fatalf("in-flight request failed during shutdown: %v", err)
	case resp := <-respCh:
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != 200 || string(body) != "ok" {
			t.Fatalf("unexpected response: %d %q", resp.StatusCode, body)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for in-flight response")
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("serveUntilSignal returned error: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("serveUntilSignal did not exit after handler completed")
	}
}

func TestUnauthenticatedNonLoopbackBindNeedsExplicitOptIn(t *testing.T) {
	cases := []struct {
		bind                    string
		authDisabled, allowOpen bool
		ok                      bool
	}{
		{"127.0.0.1:8790", true, false, true},
		{"[::1]:8790", true, false, true},
		{"192.0.2.5:8790", false, false, true},
		{"192.0.2.5:8790", true, false, false},
		{"0.0.0.0:8790", true, false, false},
		{"0.0.0.0:8790", true, true, true},
		{"not-an-address", false, false, false},
	}
	for _, c := range cases {
		_, err := validateOpenBind(c.bind, c.authDisabled, c.allowOpen)
		if (err == nil) != c.ok {
			t.Errorf("validateOpenBind(%q, %v, %v) = %v", c.bind, c.authDisabled, c.allowOpen, err)
		}
	}
	t.Setenv("YTDLP_WEB_PASSWORD_HASH", "")
	t.Setenv("YTDLP_WEB_OIDC_ISSUER", "")
	t.Setenv("YTDLP_WEB_AUTH_DISABLED", "1")
	t.Setenv("YTDLP_WEB_BIND", "0.0.0.0:8790")
	t.Setenv("YTDLP_WEB_ALLOW_OPEN_BIND", "0")
	if _, err := configFromEnv(); err == nil {
		t.Fatal("configFromEnv allowed unauthenticated non-loopback bind without opt-in")
	}
	t.Setenv("YTDLP_WEB_ALLOW_OPEN_BIND", "1")
	if _, err := configFromEnv(); err != nil {
		t.Fatalf("configFromEnv refused explicit opt-in: %v", err)
	}
}

func TestOIDCOnlyAuthErrorLinksToErrorParam(t *testing.T) {
	oidcBody := authErrorBody("Organization login failed.", false)
	if !strings.Contains(oidcBody, `href="/login?error=1"`) {
		t.Fatalf("expected OIDC-only auth error link to /login?error=1, got %s", oidcBody)
	}
	mixedBody := authErrorBody("Organization login failed.", true)
	if !strings.Contains(mixedBody, `href="/login"`) {
		t.Fatalf("expected mixed-mode auth error link to /login, got %s", mixedBody)
	}
	a := testApp(t, true)
	a.auth = testOIDCOnly(t)
	res := call(a, "GET", "/login?error=1", "", "")
	if res.status != http.StatusOK || res.header.Get("Location") != "" {
		t.Fatalf("expected 200 without redirect for /login?error=1, got %d %q", res.status, res.header.Get("Location"))
	}
}
