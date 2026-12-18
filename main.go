package main

import (
	"context"
	"embed"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

//go:embed public
var publicFiles embed.FS

const (
	appName    = "AI Space Manager"
	appVersion = "0.2.15"
)

func main() {
	log.SetFlags(0)
	port := flag.Int("port", 0, "listen port; 0 picks a free port; occupied port falls back to a free port")
	noBrowser := flag.Bool("no-browser", false, "run the HTTP service only, without opening the application window")
	browserFallback := flag.Bool("browser", false, "open in the system default browser instead of WebView2 window")
	portable := flag.Bool("portable", false, "store config/cache in a data folder next to the executable")
	dataDirFlag := flag.String("data-dir", "", "override the data directory")
	flag.Parse()

	dataDir, err := resolveDataDir(*portable, *dataDirFlag)
	if err != nil {
		fatal(err)
	}
	app, err := NewApp(dataDir, *portable || dataDirBesideExe(dataDir))
	if err != nil {
		fatal(err)
	}
	if logFile, err := openLogFile(filepath.Join(dataDir, "ai-space-manager.log")); err == nil {
		defer logFile.Close()
		log.SetOutput(io.MultiWriter(logFile, os.Stderr))
	}

	ln, actualPort, err := listen(*port)
	if err != nil {
		fatal(err)
	}
	url := fmt.Sprintf("http://127.0.0.1:%d/", actualPort)
	sub, err := fs.Sub(publicFiles, "public")
	if err != nil {
		fatal(err)
	}
	srv := &http.Server{
		Handler:           app.Routes(sub),
		ReadHeaderTimeout: 10 * time.Second,
	}

	log.Printf("%s %s (portable, local)", appName, appVersion)
	log.Printf("URL:  %s", url)
	log.Printf("Data: %s", dataDir)
	roots := app.ConfigRoots()
	if len(roots) == 0 {
		log.Printf("Roots: (none yet; choose scan directories in the app)")
	} else {
		log.Printf("Roots: %d configured", len(roots))
	}
	log.Printf("Scanning starts only after you confirm in the application window.")
	log.Printf("Close the application window to exit.")

	serveErr := make(chan error, 1)
	go func() {
		serveErr <- srv.Serve(ln)
	}()

	if !*noBrowser {
		ui, err := launchUI(url, dataDir, *browserFallback)
		if err != nil {
			var handled *dialogHandledError
			if errors.As(err, &handled) {
				log.Printf("%s: %v", appName, err)
				return
			}
			fatal(err)
		}
		startedAt := time.Now()
		go func() {
			if waitErr := ui.Wait(); waitErr != nil {
				log.Printf("application window exited: %v", waitErr)
				if time.Since(startedAt) < 3*time.Second {
					showFatalDialog(fmt.Sprintf("%s: 应用窗口启动失败：%v", appName, waitErr))
				}
			}
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			_ = srv.Shutdown(ctx)
		}()
	}

	go func() {
		ch := make(chan os.Signal, 1)
		signal.Notify(ch, os.Interrupt, syscall.SIGTERM)
		<-ch
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	}()

	if err := <-serveErr; err != nil && !errors.Is(err, http.ErrServerClosed) {
		fatal(err)
	}
}

// dialogHandledError marks an error whose user-facing dialog has already been
// shown (for example the user declined browser fallback). main logs it and
// exits without showing a second dialog.
type dialogHandledError struct {
	err error
}

func (e *dialogHandledError) Error() string { return e.err.Error() }
func (e *dialogHandledError) Unwrap() error { return e.err }

func openLogFile(path string) (*os.File, error) {
	if info, err := os.Stat(path); err == nil && info.Size() > 1<<20 {
		oldPath := path + ".old"
		_ = os.Remove(oldPath)
		_ = os.Rename(path, oldPath)
	}
	return os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
}

func fatal(err error) {
	message := fmt.Sprintf("%s: %v", appName, err)
	log.Print(message)
	if os.Getenv("AI_WORK_MANAGER_NO_DIALOG") != "1" {
		showFatalDialog(message)
	}
	os.Exit(1)
}

func resolveDataDir(portable bool, override string) (string, error) {
	switch {
	case override != "":
		return prepareDataDir(override)
	case os.Getenv("AI_WORK_MANAGER_DATA") != "":
		return prepareDataDir(os.Getenv("AI_WORK_MANAGER_DATA"))
	}

	exeDir := ""
	if exe, err := os.Executable(); err == nil {
		if resolved, err := filepath.EvalSymlinks(exe); err == nil {
			exe = resolved
		}
		exeDir = filepath.Dir(exe)
	}

	candidates := make([]string, 0, 4)
	addCandidate := func(dir string) {
		if dir == "" {
			return
		}
		abs, err := filepath.Abs(dir)
		if err != nil {
			return
		}
		for _, existing := range candidates {
			if existing == abs {
				return
			}
		}
		candidates = append(candidates, abs)
	}

	if portable {
		if exeDir != "" {
			addCandidate(filepath.Join(exeDir, "data"))
		}
	} else {
		// A copied exe is self-contained by default: keep data beside it when that
		// folder is writable. If the exe sits in a read-only location (e.g. Program
		// Files), fall through to the per-user data directories below.
		if exeDir != "" {
			addCandidate(filepath.Join(exeDir, "data"))
		}
		if base, err := os.UserConfigDir(); err == nil && base != "" {
			addCandidate(filepath.Join(base, "AISpaceManager"))
		}
		if base := os.Getenv("LOCALAPPDATA"); base != "" {
			addCandidate(filepath.Join(base, "AISpaceManager"))
		}
	}
	if base := os.Getenv("TEMP"); base != "" {
		addCandidate(filepath.Join(base, "AISpaceManager"))
	}
	if exeDir != "" {
		addCandidate(filepath.Join(exeDir, "data"))
	}
	if len(candidates) == 0 {
		return "", errors.New("无法定位可写数据目录；请使用 --data-dir 指定一个可写目录")
	}

	var failures []string
	for _, dir := range candidates {
		prepared, err := prepareDataDir(dir)
		if err == nil {
			return prepared, nil
		}
		failures = append(failures, fmt.Sprintf("%s（%v）", dir, err))
	}
	return "", fmt.Errorf("无法创建可写数据目录；已尝试：%s。请使用 --data-dir 指定一个可写目录", strings.Join(failures, "；"))
}

func dataDirBesideExe(dataDir string) bool {
	exe, err := os.Executable()
	if err != nil {
		return false
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	exeData, errA := filepath.Abs(filepath.Join(filepath.Dir(exe), "data"))
	actual, errB := filepath.Abs(dataDir)
	if errA != nil || errB != nil {
		return false
	}
	return strings.EqualFold(filepath.Clean(exeData), filepath.Clean(actual))
}

func prepareDataDir(dir string) (string, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(abs, 0o755); err != nil {
		return "", err
	}
	probe, err := os.CreateTemp(abs, ".awm-write-test-*")
	if err != nil {
		return "", err
	}
	name := probe.Name()
	_ = probe.Close()
	_ = os.Remove(name)
	return abs, nil
}

func listen(port int) (net.Listener, int, error) {
	try := func(p int) (net.Listener, int, error) {
		ln, err := net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", p))
		if err != nil {
			return nil, 0, err
		}
		return ln, ln.Addr().(*net.TCPAddr).Port, nil
	}
	if port <= 0 {
		return try(0)
	}
	ln, actual, err := try(port)
	if err == nil {
		return ln, actual, nil
	}
	// Default port occupied: switch to a free one instead of failing.
	return try(0)
}
