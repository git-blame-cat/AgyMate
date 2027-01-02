import AppKit
import Foundation
import ServiceManagement
import WebKit

final class GeminiHubAppDelegate: NSObject, NSApplicationDelegate, NSWindowDelegate, NSMenuDelegate {
  private var statusItem: NSStatusItem?
  private var launchAtLoginItem: NSMenuItem?
  private var guardianPauseItem: NSMenuItem?
  private var currentGuardianMode: String = "managed"
  private var lastActiveGuardianMode: String = "managed"
  private var sigTermSource: DispatchSourceSignal?
  private var window: NSWindow?
  private var webView: WKWebView?
  private var serverProcess: Process?
  private var serverURL: URL?
  private var serverAddr: String?
  private var serverToken: String?
  private var healthPollTimer: Timer?
  private var restartTimestamps: [Date] = []
  private var isTerminating = false
  private var startHidden = CommandLine.arguments.contains("--background")

  private static func isLaunchedAsLoginItem() -> Bool {
    guard let event = NSAppleEventManager.shared().currentAppleEvent else { return false }
    guard event.eventID == AEEventID(kAEOpenApplication) else { return false }
    guard let prop = event.paramDescriptor(forKeyword: AEKeyword(keyAEPropData)) else { return false }
    return prop.enumCodeValue == DescType(keyAELaunchedAsLogInItem)
  }

  func applicationDidFinishLaunching(_ notification: Notification) {
    // 拦截 SIGTERM 并转为优雅退出，确保热更新或外部停服时能进入 applicationWillTerminate 回收后端与 Guardian 子进程
    signal(SIGTERM, SIG_IGN)
    let termSrc = DispatchSource.makeSignalSource(signal: SIGTERM, queue: .main)
    termSrc.setEventHandler {
      NSApp.terminate(nil)
    }
    termSrc.resume()
    self.sigTermSource = termSrc

    if Self.isLaunchedAsLoginItem() {
      startHidden = true
    }
    NSApp.setActivationPolicy(.accessory)
    setupMainMenu()
    setupStatusItem()
    startBackendAndShowWindow()
  }

  func applicationShouldHandleReopen(_ sender: NSApplication, hasVisibleWindows flag: Bool) -> Bool {
    showMainWindow()
    return true
  }

  func applicationWillTerminate(_ notification: Notification) {
    isTerminating = true
    healthPollTimer?.invalidate()
    healthPollTimer = nil
    if let proc = serverProcess, proc.isRunning {
      proc.terminate()
      // 等待 gemini-hub 并行停完 HTTP / 内置 host-daemon / guardian 并释放锁（Go 侧上限 2s，此处留足 3.5s 余量）
      let deadline = Date().addingTimeInterval(3.5)
      while proc.isRunning && Date() < deadline {
        Thread.sleep(forTimeInterval: 0.05)
      }
      if proc.isRunning {
        kill(proc.processIdentifier, SIGKILL)
      }
    }
  }

  func windowShouldClose(_ sender: NSWindow) -> Bool {
    // 关闭窗口时隐藏到菜单栏并切回 accessory，从 Dock 消失但保留后台状态服务常驻
    hideMainWindow()
    return false
  }

  private func setupMainMenu() {
    let mainMenu = NSMenu()
    let appMenuItem = NSMenuItem()
    mainMenu.addItem(appMenuItem)
    let appMenu = NSMenu()
    appMenu.addItem(withTitle: "打开状态页", action: #selector(showMainWindowAction), keyEquivalent: "o")
    appMenu.addItem(withTitle: "刷新状态", action: #selector(reloadWebViewAction), keyEquivalent: "r")
    appMenu.addItem(.separator())
    appMenu.addItem(withTitle: "关闭窗口", action: #selector(closeWindowAction), keyEquivalent: "w")
    appMenu.addItem(withTitle: "退出 Gemini Hub", action: #selector(NSApplication.terminate(_:)), keyEquivalent: "q")
    appMenuItem.submenu = appMenu
    NSApp.mainMenu = mainMenu
  }

  private func setupStatusItem() {
    let item = NSStatusBar.system.statusItem(withLength: NSStatusItem.variableLength)
    if let button = item.button {
      if let img = NSImage(systemSymbolName: "sparkles", accessibilityDescription: "Gemini Hub") {
        img.isTemplate = true
        button.image = img
      } else {
        button.title = "G"
      }
      button.toolTip = "Gemini Hub · 状态监控"
    }

    let menu = NSMenu()
    menu.delegate = self
    let openItem = NSMenuItem(title: "打开 Gemini Hub 状态页", action: #selector(showMainWindowAction), keyEquivalent: "")
    openItem.target = self
    menu.addItem(openItem)

    let reloadItem = NSMenuItem(title: "刷新状态", action: #selector(reloadWebViewAction), keyEquivalent: "")
    reloadItem.target = self
    menu.addItem(reloadItem)

    let pauseItem = NSMenuItem(title: "暂停自动审批", action: #selector(toggleGuardianPause), keyEquivalent: "")
    pauseItem.target = self
    menu.addItem(pauseItem)
    self.guardianPauseItem = pauseItem

    let loginItem = NSMenuItem(title: "开机静默启动", action: #selector(toggleLaunchAtLogin), keyEquivalent: "")
    loginItem.target = self
    menu.addItem(loginItem)
    self.launchAtLoginItem = loginItem
    refreshLaunchAtLoginItemState()

    menu.addItem(.separator())

    let fdaItem = NSMenuItem(title: "打开完全磁盘访问权限", action: #selector(openFDASettings), keyEquivalent: "")
    fdaItem.target = self
    menu.addItem(fdaItem)

    let axItem = NSMenuItem(title: "打开辅助功能权限", action: #selector(openAXSettings), keyEquivalent: "")
    axItem.target = self
    menu.addItem(axItem)

    let logsItem = NSMenuItem(title: "打开 Dock 日志目录", action: #selector(openLogsDir), keyEquivalent: "")
    logsItem.target = self
    menu.addItem(logsItem)

    menu.addItem(.separator())

    let quitItem = NSMenuItem(title: "退出 Gemini Hub", action: #selector(quitApp), keyEquivalent: "q")
    quitItem.target = self
    menu.addItem(quitItem)

    item.menu = menu
    self.statusItem = item
  }

  private func openBackendErrorLogHandle() -> FileHandle {
    let dir = FileManager.default.homeDirectoryForCurrentUser
      .appendingPathComponent("Library/Logs/Gemini Hub")
    try? FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
    let logURL = dir.appendingPathComponent("hub-server.log")
    if let attrs = try? FileManager.default.attributesOfItem(atPath: logURL.path),
       let size = attrs[.size] as? UInt64, size > 5 * 1024 * 1024 {
      try? Data().write(to: logURL)
    }
    if !FileManager.default.fileExists(atPath: logURL.path) {
      FileManager.default.createFile(atPath: logURL.path, contents: nil)
    }
    if let fh = try? FileHandle(forWritingTo: logURL) {
      _ = try? fh.seekToEnd()
      return fh
    }
    return FileHandle.nullDevice
  }

  private func startBackendAndShowWindow(isAutoRestart: Bool = false) {
    guard let exeDir = Bundle.main.executableURL?.deletingLastPathComponent() else {
      showError("无法定位应用目录。")
      return
    }
    let backendURL = exeDir.appendingPathComponent("gemini-hub")
    guard FileManager.default.isExecutableFile(atPath: backendURL.path) else {
      showError("应用包缺少 gemini-hub 组件：\(backendURL.path)")
      return
    }

    let proc = Process()
    proc.executableURL = backendURL
    proc.arguments = [
      "--addr", "127.0.0.1:0",
      "--app-path", Bundle.main.bundlePath,
    ]
    let outPipe = Pipe()
    let errHandle = openBackendErrorLogHandle()
    proc.standardOutput = outPipe
    proc.standardError = errHandle
    proc.standardInput = FileHandle.nullDevice

    proc.terminationHandler = { [weak self] p in
      DispatchQueue.main.async {
        guard let self, !self.isTerminating else { return }
        self.updateTrayIcon(healthy: false, tooltip: "Gemini Hub · 后端意外退出，正在尝试恢复…")
        let now = Date()
        self.restartTimestamps = self.restartTimestamps.filter { now.timeIntervalSince($0) < 60.0 }
        if self.restartTimestamps.count < 3 {
          self.restartTimestamps.append(now)
          DispatchQueue.main.asyncAfter(deadline: .now() + 1.5) { [weak self] in
            guard let self, !self.isTerminating else { return }
            self.startBackendAndShowWindow(isAutoRestart: true)
          }
          return
        }
        self.showError("本地状态服务连续异常退出（退出码 \(p.terminationStatus)）。")
      }
    }

    do {
      try proc.run()
    } catch {
      showError("启动状态服务失败：\(error.localizedDescription)")
      return
    }
    self.serverProcess = proc

    DispatchQueue.global(qos: .userInitiated).async { [weak self] in
      let fh = outPipe.fileHandleForReading
      var buf = Data()
      let deadline = Date().addingTimeInterval(8.0)
      var parsedURL: URL?
      var parsedAddr: String?
      var parsedToken: String?

      while Date() < deadline {
        let chunk = fh.availableData
        if chunk.isEmpty { break }
        buf.append(chunk)
        if let nl = buf.firstIndex(of: 0x0A) {
          let lineData = buf.subdata(in: 0..<nl)
          if let obj = try? JSONSerialization.jsonObject(with: lineData) as? [String: Any],
             let urlStr = obj["url"] as? String,
             let u = URL(string: urlStr) {
            parsedURL = u
            parsedAddr = obj["addr"] as? String
            parsedToken = obj["token"] as? String
          }
          break
        }
      }

      DispatchQueue.main.async {
        guard let self else { return }
        if let u = parsedURL {
          self.serverURL = u
          self.serverAddr = parsedAddr
          self.serverToken = parsedToken
          self.startHealthPolling()
          if isAutoRestart {
            if let win = self.window, win.isVisible, let wv = self.webView {
              wv.load(URLRequest(url: u))
            }
          } else if !self.startHidden {
            self.showMainWindow()
          }
        } else {
          self.updateTrayIcon(healthy: false, tooltip: "Gemini Hub · 等待本地状态服务就绪超时")
          if !isAutoRestart {
            self.showError("等待本地状态服务就绪超时。")
          }
        }
      }
    }
  }

  private func updateTrayIcon(healthy: Bool, tooltip: String) {
    guard let button = statusItem?.button else { return }
    let symbolName = healthy ? "sparkles" : "exclamationmark.triangle"
    if let img = NSImage(systemSymbolName: symbolName, accessibilityDescription: "Gemini Hub") {
      img.isTemplate = true
      button.image = img
    }
    button.toolTip = tooltip
  }

  private func startHealthPolling() {
    healthPollTimer?.invalidate()
    pollHealthOnce()
    healthPollTimer = Timer.scheduledTimer(withTimeInterval: 15.0, repeats: true) { [weak self] _ in
      self?.pollHealthOnce()
    }
  }

  private func pollHealthOnce() {
    guard let addr = serverAddr, let token = serverToken,
          let url = URL(string: "http://\(addr)/api/health") else { return }
    var req = URLRequest(url: url)
    req.timeoutInterval = 3.0
    req.setValue("Bearer \(token)", forHTTPHeaderField: "Authorization")
    URLSession.shared.dataTask(with: req) { [weak self] data, resp, err in
      DispatchQueue.main.async {
        guard let self, !self.isTerminating else { return }
        guard err == nil,
              (resp as? HTTPURLResponse)?.statusCode == 200,
              let data = data,
              let obj = try? JSONSerialization.jsonObject(with: data) as? [String: Any] else {
          self.updateTrayIcon(healthy: false, tooltip: "Gemini Hub · 状态探测失败")
          return
        }
        var issues: [String] = []
        if (obj["hostDaemonHealthy"] as? Bool) != true {
          issues.append("守护离线")
        }
        if (obj["fullDiskAccess"] as? String) != "granted" {
          issues.append("待授完全磁盘访问")
        }
        let gEmbedded = (obj["guardianEmbedded"] as? Bool) == true
        if let mode = obj["guardianMode"] as? String, !mode.isEmpty {
          self.currentGuardianMode = mode
          if mode != "pause" {
            self.lastActiveGuardianMode = mode
          }
          self.updateGuardianPauseMenuTitle()
        }
        if gEmbedded, (obj["guardianTrusted"] as? Bool) == false {
          issues.append("Guardian 待授辅助功能")
        }
        if issues.isEmpty {
          self.updateTrayIcon(healthy: true, tooltip: "Gemini Hub · 运行正常")
        } else {
          self.updateTrayIcon(healthy: false, tooltip: "Gemini Hub · 注意：" + issues.joined(separator: " / "))
        }
      }
    }.resume()
  }

  private func ensureWindow() {
    if window != nil { return }
    let config = WKWebViewConfiguration()
    let wv = WKWebView(frame: .zero, configuration: config)
    wv.setValue(false, forKey: "drawsBackground")

    let win = NSWindow(
      contentRect: NSRect(x: 0, y: 0, width: 1040, height: 700),
      styleMask: [.titled, .closable, .miniaturizable, .resizable],
      backing: .buffered,
      defer: false
    )
    win.minSize = NSSize(width: 760, height: 520)
    win.title = "Gemini Hub"
    win.titlebarAppearsTransparent = false
    win.isReleasedWhenClosed = false
    win.center()
    win.delegate = self
    win.contentView = wv

    self.webView = wv
    self.window = win
    if let u = serverURL {
      wv.load(URLRequest(url: u))
    }
  }

  private func showMainWindow() {
    ensureWindow()
    if let wv = webView, wv.url == nil, let u = serverURL {
      wv.load(URLRequest(url: u))
    }
    if NSApp.activationPolicy() != .regular {
      NSApp.setActivationPolicy(.regular)
    }
    window?.makeKeyAndOrderFront(nil)
    NSApp.activate(ignoringOtherApps: true)
  }

  private func hideMainWindow() {
    window?.orderOut(nil)
    if NSApp.activationPolicy() != .accessory {
      NSApp.setActivationPolicy(.accessory)
    }
  }

  @objc private func showMainWindowAction() { showMainWindow() }

  @objc private func closeWindowAction() { hideMainWindow() }

  @objc private func reloadWebViewAction() {
    if let wv = webView {
      wv.reload()
    } else {
      showMainWindow()
    }
  }

  func menuWillOpen(_ menu: NSMenu) {
    refreshLaunchAtLoginItemState()
    updateGuardianPauseMenuTitle()
  }

  private func updateGuardianPauseMenuTitle() {
    if currentGuardianMode == "pause" {
      guardianPauseItem?.title = "恢复自动审批（当前已暂停）"
    } else {
      guardianPauseItem?.title = "暂停自动审批（当前 \(currentGuardianMode)）"
    }
  }

  @objc private func toggleGuardianPause() {
    guard let addr = serverAddr, let token = serverToken,
          let url = URL(string: "http://\(addr)/api/action/guardian-mode") else { return }
    let nextMode = (currentGuardianMode == "pause") ? lastActiveGuardianMode : "pause"
    var req = URLRequest(url: url)
    req.httpMethod = "POST"
    req.timeoutInterval = 3.0
    req.setValue("Bearer \(token)", forHTTPHeaderField: "Authorization")
    req.setValue("application/json", forHTTPHeaderField: "Content-Type")
    req.httpBody = try? JSONSerialization.data(withJSONObject: ["mode": nextMode])
    URLSession.shared.dataTask(with: req) { [weak self] data, resp, err in
      DispatchQueue.main.async {
        guard let self else { return }
        let statusCode = (resp as? HTTPURLResponse)?.statusCode ?? 0
        let obj = data.flatMap { try? JSONSerialization.jsonObject(with: $0) as? [String: Any] }
        guard err == nil, statusCode == 200, (obj?["ok"] as? Bool) == true else {
          let errMsg = (obj?["error"] as? String) ?? err?.localizedDescription ?? "HTTP \(statusCode)"
          self.showError("切换自动审批模式失败：\(errMsg)", title: "Gemini Hub 操作失败")
          self.pollHealthOnce()
          return
        }
        self.currentGuardianMode = nextMode
        if nextMode != "pause" {
          self.lastActiveGuardianMode = nextMode
        }
        self.updateGuardianPauseMenuTitle()
        self.pollHealthOnce()
        if let win = self.window, win.isVisible, let wv = self.webView {
          wv.reload()
        }
      }
    }.resume()
  }

  private func refreshLaunchAtLoginItemState() {
    guard #available(macOS 13.0, *) else { return }
    launchAtLoginItem?.state = (SMAppService.mainApp.status == .enabled) ? .on : .off
  }

  @objc private func toggleLaunchAtLogin() {
    guard #available(macOS 13.0, *) else { return }
    do {
      if SMAppService.mainApp.status == .enabled {
        try SMAppService.mainApp.unregister()
      } else {
        try SMAppService.mainApp.register()
        if SMAppService.mainApp.status == .requiresApproval {
          showNotice("请在「系统设置 → 通用 → 登录项」中允许 Gemini Hub 开机启动。")
          SMAppService.openSystemSettingsLoginItems()
        }
      }
    } catch {
      showError("设置开机启动失败：\(error.localizedDescription)", title: "Gemini Hub 操作失败")
    }
    refreshLaunchAtLoginItemState()
  }

  private func showNotice(_ msg: String) {
    NSApp.activate(ignoringOtherApps: true)
    let alert = NSAlert()
    alert.alertStyle = .informational
    alert.messageText = "需要系统批准"
    alert.informativeText = msg
    alert.addButton(withTitle: "知道了")
    alert.runModal()
  }

  @objc private func openFDASettings() {
    if let u = URL(string: "x-apple.systempreferences:com.apple.preference.security?Privacy_AllFiles") {
      NSWorkspace.shared.open(u)
    }
  }

  @objc private func openAXSettings() {
    if let u = URL(string: "x-apple.systempreferences:com.apple.preference.security?Privacy_Accessibility") {
      NSWorkspace.shared.open(u)
    }
  }

  @objc private func openLogsDir() {
    let dir = FileManager.default.homeDirectoryForCurrentUser
      .appendingPathComponent("Library/Logs/Gemini Hub")
    try? FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
    NSWorkspace.shared.open(dir)
  }

  @objc private func quitApp() {
    NSApp.terminate(nil)
  }

  private func showError(_ msg: String, title: String = "Gemini Hub 启动异常") {
    NSApp.activate(ignoringOtherApps: true)
    let alert = NSAlert()
    alert.alertStyle = .critical
    alert.messageText = title
    alert.informativeText = msg
    alert.addButton(withTitle: "知道了")
    alert.runModal()
  }
}

let app = NSApplication.shared
let delegate = GeminiHubAppDelegate()
app.delegate = delegate
app.run()
