package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"github.com/realchendahuang/AgyMate/internal/dock"
)

type hubApp struct {
	token    string
	appPath  string
	cliPath  string
	dockDir  string
	stateDir string
	engine   *dock.Engine
	shellSrv *dock.ShellMCPServer

	// 启动时一次性采集静态签名信息，避免 6s/15s 状态轮询重复 fork codesign
	appCodesign codesignBrief
	cliCodesign codesignBrief

	gemInfoMu      sync.Mutex
	gemInfoMtime   time.Time
	gemInfoChecked bool
	gemInfoVersion string
	gemInfoBundle  string

	mu         sync.RWMutex
	lastAX     *axCheckResult
	lastUpdate *updateInfo
	updating   atomic.Bool

	daemonMu     sync.Mutex
	daemonParent context.Context
	daemonCancel context.CancelFunc
	daemonDone   chan struct{}

	guardMu      sync.Mutex
	guardCancel  context.CancelFunc
	guardDone    chan struct{}
	guardGen     atomic.Uint64
	guardRunning atomic.Bool
}

func resolveBundledAXHelperPath() string {
	if selfExe, err := os.Executable(); err == nil {
		cand := filepath.Join(filepath.Dir(selfExe), "gemini-ax-helper")
		if st, serr := os.Stat(cand); serr == nil && !st.IsDir() {
			return cand
		}
	}
	return dock.BundledHelperPath()
}

func (a *hubApp) resolveAXHelperPath() string {
	return resolveBundledAXHelperPath()
}

func (a *hubApp) stopEmbeddedHostDaemonLocked() {
	cancel := a.daemonCancel
	done := a.daemonDone
	a.daemonCancel = nil
	a.daemonDone = nil
	if cancel != nil {
		cancel()
	}
	if done != nil {
		<-done
	}
}

func (a *hubApp) stopEmbeddedHostDaemon() {
	a.daemonMu.Lock()
	defer a.daemonMu.Unlock()
	a.stopEmbeddedHostDaemonLocked()
}

func (a *hubApp) startEmbeddedHostDaemon() {
	// 卸载遗留的独立 host-daemon LaunchAgent，避免与内置守护双活竞争覆盖 host-daemon.json
	_ = dock.UninstallHostDaemonLaunchAgent()

	// 全程持锁串行化 stop + start，防止前端连点重启导致双 goroutine 泄漏
	a.daemonMu.Lock()
	defer a.daemonMu.Unlock()
	a.stopEmbeddedHostDaemonLocked()

	parent := a.daemonParent
	if parent == nil {
		parent = context.Background()
	}
	dctx, cancel := context.WithCancel(parent)
	done := make(chan struct{})
	a.daemonCancel = cancel
	a.daemonDone = done
	shellSrv := a.shellSrv

	go func() {
		defer close(done)
		if err := dock.ServeHostDaemonWithServer(dctx, shellSrv); err != nil && dctx.Err() == nil {
			fmt.Fprintf(os.Stderr, "embedded host-daemon error: %v\n", err)
		}
	}()
}

func (a *hubApp) isEmbeddedGuardianRunning() bool {
	return a.guardRunning.Load()
}

func (a *hubApp) stopEmbeddedGuardianLocked() {
	cancel := a.guardCancel
	done := a.guardDone
	a.guardCancel = nil
	a.guardDone = nil
	a.guardRunning.Store(false)
	if cancel != nil {
		cancel()
	}
	if done != nil {
		<-done
	}
}

func (a *hubApp) stopEmbeddedGuardian() {
	a.guardMu.Lock()
	defer a.guardMu.Unlock()
	a.stopEmbeddedGuardianLocked()
}

func (a *hubApp) startEmbeddedGuardian() error {
	if runtime.GOOS != "darwin" {
		return fmt.Errorf("内置 Guardian 仅支持 macOS")
	}
	if a.resolveAXHelperPath() == "" {
		return fmt.Errorf("未找到内置 gemini-ax-helper 可执行文件")
	}
	// 卸载遗留的独立 LaunchAgent，避免双 guardian 竞争锁与 TCC 权限分裂
	_ = dock.UninstallGuardianLaunchAgent()

	// 全程持锁串行化 stop + start；子 goroutine 仅原子更新 guardRunning，杜绝死锁与双实例泄漏
	a.guardMu.Lock()
	defer a.guardMu.Unlock()
	a.stopEmbeddedGuardianLocked()

	parent := a.daemonParent
	if parent == nil {
		parent = context.Background()
	}
	gctx, cancel := context.WithCancel(parent)
	done := make(chan struct{})
	myGen := a.guardGen.Add(1)
	a.guardCancel = cancel
	a.guardDone = done
	a.guardRunning.Store(true)

	// 直接复用 dock.Engine.RunGuardianDaemon，统一遵循 ResolveEffectiveGuardianPolicy 的 fail-closed 校验与退避重启
	go func() {
		defer func() {
			if a.guardGen.Load() == myGen {
				a.guardRunning.Store(false)
			}
			close(done)
		}()
		if err := a.engine.RunGuardianDaemon(gctx, 2*time.Second, "", ""); err != nil && gctx.Err() == nil {
			fmt.Fprintf(os.Stderr, "embedded guardian error: %v\n", err)
		}
	}()
	return nil
}

// stopAllEmbedded 并行终止内置 guardian 与 host-daemon，确保在 2s 内完成锁释放与状态文件清理。
func (a *hubApp) stopAllEmbedded() {
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		a.stopEmbeddedGuardian()
	}()
	go func() {
		defer wg.Done()
		a.stopEmbeddedHostDaemon()
	}()
	wg.Wait()
}
