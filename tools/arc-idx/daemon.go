package main

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/fsnotify/fsnotify"
)

// parseWatchTTL 解析 --ttl 参数，同时兼容纯分钟数与Go时长表达式
// 请求体
// raw 原始命令行参数字符串
// 响应体
// d 解析后的超时时长
// err 格式非法错误
func parseWatchTTL(raw string) (time.Duration, error) {
	// 1. 优先尝试按整数分钟解析，兼容 --ttl 15
	trimmed := strings.TrimSpace(raw)
	if mins, err := strconv.Atoi(trimmed); err == nil {
		if mins <= 0 {
			return 0, fmt.Errorf("ttl minutes must be positive, got %d", mins)
		}
		return time.Duration(mins) * time.Minute, nil
	}
	// 2. 回退标准 time.ParseDuration 解析（如 15m、1h）
	d, err := time.ParseDuration(trimmed)
	if err != nil {
		return 0, err
	}
	if d <= 0 {
		return 0, fmt.Errorf("ttl duration must be positive, got %s", d)
	}
	return d, nil
}

// cmdWatch runs the foreground incremental indexer required by arc:explore:
// fsnotify-driven rebuilds with debounce, an idle TTL so RAM is released
// when nobody is working, a hard memory limit, and orphan self-termination.
func cmdWatch(args []string) error {
	sfs := newSubFlagSet("watch")
	repoDir := sfs.fl.String("repo", ".", "repository root or any directory inside it")
	ttlStr := sfs.fl.String("ttl", "30m", "exit after this long without file events (minutes or duration, e.g. 15 or 30m)")
	memMB := sfs.fl.Int64("mem", 512, "soft memory limit in MiB (Go GC target)")
	debounce := sfs.fl.Duration("debounce", 800*time.Millisecond, "quiet period before reindexing")
	pidFile := sfs.fl.Bool("pidfile", false, "write .ai-code-index/daemon.pid (used by daemon start)")
	if err := sfs.parse(args); err != nil {
		return err
	}
	ttlVal, err := parseWatchTTL(*ttlStr)
	if err != nil {
		return fmt.Errorf("invalid --ttl %q: %w", *ttlStr, err)
	}
	ttl := &ttlVal
	repo, err := findRepo(*repoDir)
	if err != nil {
		return err
	}
	debug.SetMemoryLimit(*memMB << 20)

	if *pidFile {
		if pid, alive := daemonState(repo); alive {
			return fmt.Errorf("daemon already running with pid %d", pid)
		}
		if err := os.MkdirAll(repo.MetaDir, 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(repo.PidFile, []byte(fmt.Sprint(os.Getpid())), 0o644); err != nil {
			return err
		}
		defer os.Remove(repo.PidFile)
	}

	// Initial full build so the watcher always serves a fresh index.
	if err := reindexQuiet(repo); err != nil {
		return err
	}
	fmt.Printf("watching %s (ttl %s, mem limit %d MiB)\n", repo.Root, *ttl, *memMB)

	watcher, err := fsnotify.NewWatcher()
	if err != nil {
		return err
	}
	defer watcher.Close()
	ignore := repo.ignoreSet()
	addDirs := func() {
		filepath.WalkDir(repo.Root, func(path string, d fs.DirEntry, err error) error {
			if err != nil || !d.IsDir() {
				return nil
			}
			name := d.Name()
			if path != repo.Root && (ignore[name] || strings.HasPrefix(name, ".")) {
				return fs.SkipDir
			}
			watcher.Add(path)
			return nil
		})
	}
	addDirs()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)

	ppid := os.Getppid()
	orphanTick := time.NewTicker(30 * time.Second)
	defer orphanTick.Stop()
	idle := time.NewTimer(*ttl)
	defer idle.Stop()
	var pending *time.Timer
	pendingC := make(<-chan time.Time) // nil-like channel until a change arrives

	for {
		select {
		case ev := <-watcher.Events:
			base := filepath.Base(ev.Name)
			if ignore[base] || strings.HasPrefix(base, ".") {
				continue
			}
			if ev.Op&fsnotify.Create != 0 {
				if st, err := os.Stat(ev.Name); err == nil && st.IsDir() {
					addDirs()
				}
			}
			if pending == nil {
				pending = time.NewTimer(*debounce)
			} else {
				pending.Reset(*debounce)
			}
			pendingC = pending.C
			if !idle.Stop() {
				select {
				case <-idle.C:
				default:
				}
			}
			idle.Reset(*ttl)
		case <-pendingC:
			pendingC = make(<-chan time.Time)
			start := time.Now()
			if err := reindexQuiet(repo); err != nil {
				fmt.Fprintf(os.Stderr, "reindex failed: %v\n", err)
			} else {
				fmt.Printf("reindexed in %s\n", time.Since(start).Round(time.Millisecond))
			}
		case <-orphanTick.C:
			// If the parent terminal/IDE died we get re-parented; exit to
			// avoid zombie daemons.
			if os.Getppid() != ppid && os.Getppid() == 1 {
				fmt.Println("parent process gone; exiting")
				return nil
			}
		case <-idle.C:
			fmt.Printf("idle for %s; exiting to release memory\n", *ttl)
			return nil
		case sig := <-sigCh:
			fmt.Printf("received %s; exiting\n", sig)
			return nil
		case err := <-watcher.Errors:
			fmt.Fprintf(os.Stderr, "watch error: %v\n", err)
		}
	}
}

func reindexQuiet(repo *Repo) error {
	files, err := walkRepo(repo)
	if err != nil {
		return err
	}
	if err := buildZoekt(repo, files); err != nil {
		return err
	}
	_ = saveManifest(repo, collectRepoHashes(repo, files))
	if err := buildTags(repo, files); err != nil {
		fmt.Fprintf(os.Stderr, "warning: ctags rebuild failed: %v\n", err)
	}
	return nil
}

// cmdDaemon manages a detached background watcher with a pid file.
func cmdDaemon(args []string) error {
	sfs := newSubFlagSet("daemon")
	repoDir := sfs.fl.String("repo", ".", "repository root or any directory inside it")
	positional, err := sfs.parseInterleaved(args)
	if err != nil {
		return err
	}
	if len(positional) < 1 {
		return sfs.usageError("missing positional <start|stop|status|restart> action")
	}
	sub := positional[0]
	repo, err := findRepo(*repoDir)
	if err != nil {
		return err
	}

	switch sub {
	case "start":
		return daemonStart(repo)
	case "stop":
		return daemonStop(repo)
	case "status":
		pid, alive := daemonState(repo)
		idxTime := indexMTime(repo)
		return emitRawJSON(json.MarshalIndent(daemonStatusResponse{
			PID:        pid,
			Alive:      alive,
			IndexDir:   repo.IndexDir,
			IndexAge:   ageOrNone(idxTime),
			LogFile:    filepath.Join(repo.MetaDir, "daemon.log"),
			StaleIndex: !idxTime.IsZero() && newestSourceMTime(repo).After(idxTime),
		}, "", "  "))
	case "restart":
		if err := daemonStop(repo); err != nil {
			fmt.Fprintf(os.Stderr, "stop: %v\n", err)
		}
		return daemonStart(repo)
	default:
		return sfs.usageError(fmt.Sprintf("unknown daemon action %q (expected start|stop|status|restart)", sub))
	}
}

func daemonStart(repo *Repo) error {
	if pid, alive := daemonState(repo); alive {
		return fmt.Errorf("already running with pid %d", pid)
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(repo.MetaDir, 0o755); err != nil {
		return err
	}
	logPath := filepath.Join(repo.MetaDir, "daemon.log")
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return err
	}
	defer logFile.Close()

	cmd := exec.Command(self, "watch", "--repo", repo.Root, "--pidfile")
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	fmt.Printf("daemon started with pid %d (log: %s)\n", cmd.Process.Pid, logPath)
	return cmd.Process.Release()
}

func daemonStop(repo *Repo) error {
	pid, alive := daemonState(repo)
	if pid == 0 {
		return fmt.Errorf("no pid file at %s", repo.PidFile)
	}
	if !alive {
		os.Remove(repo.PidFile)
		return fmt.Errorf("pid %d not running; removed stale pid file", pid)
	}
	if err := syscall.Kill(pid, syscall.SIGTERM); err != nil {
		return err
	}
	for i := 0; i < 50; i++ {
		if _, alive := daemonState(repo); !alive {
			os.Remove(repo.PidFile)
			fmt.Printf("daemon %d stopped\n", pid)
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return fmt.Errorf("daemon %d did not exit after SIGTERM", pid)
}

func ageOrNone(t time.Time) string {
	if t.IsZero() {
		return "none"
	}
	return time.Since(t).Round(time.Second).String()
}
