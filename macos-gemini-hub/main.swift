import AppKit
import Foundation
import WebKit

final class GeminiHubAppDelegate: NSObject, NSApplicationDelegate, NSWindowDelegate {
  private var statusItem: NSStatusItem?
  private var window: NSWindow?
  private var webView: WKWebView?
  private var serverProcess: Process?
  private var serverURL: URL?
  private var isTerminating = false
  private let startHidden = CommandLine.arguments.contains("--background")

  func applicationDidFinishLaunching(_ notification: Notification) {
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
    if let proc = serverProcess, proc.isRunning {
      proc.terminate()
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
    let openItem = NSMenuItem(title: "打开 Gemini Hub 状态页", action: #selector(showMainWindowAction), keyEquivalent: "")
    openItem.target = self
    menu.addItem(openItem)

    let reloadItem = NSMenuItem(title: "刷新状态", action: #selector(reloadWebViewAction), keyEquivalent: "")
    reloadItem.target = self
    menu.addItem(reloadItem)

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

  private func startBackendAndShowWindow() {
    guard let exeDir = Bundle.main.executableURL?.deletingLastPathComponent() else {
      showError("无法定位应用目录。")
      return
    }
    let backendURL = exeDir.appendingPathComponent("gemini-hub-server")
    guard FileManager.default.isExecutableFile(atPath: backendURL.path) else {
      showError("应用包缺少 gemini-hub-server 组件：\(backendURL.path)")
      return
    }

    let proc = Process()
    proc.executableURL = backendURL
    proc.arguments = [
      "--addr", "127.0.0.1:0",
      "--app-path", Bundle.main.bundlePath,
    ]
    let outPipe = Pipe()
    proc.standardOutput = outPipe
    proc.standardError = FileHandle.nullDevice
    proc.standardInput = FileHandle.nullDevice

    proc.terminationHandler = { [weak self] p in
      DispatchQueue.main.async {
        guard let self, !self.isTerminating else { return }
        self.showError("本地状态服务意外退出（退出码 \(p.terminationStatus)）。")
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
          }
          break
        }
      }

      DispatchQueue.main.async {
        guard let self else { return }
        if let u = parsedURL {
          self.serverURL = u
          if !self.startHidden {
            self.showMainWindow()
          }
        } else {
          self.showError("等待本地状态服务就绪超时。")
        }
      }
    }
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

  private func showError(_ msg: String) {
    NSApp.activate(ignoringOtherApps: true)
    let alert = NSAlert()
    alert.alertStyle = .critical
    alert.messageText = "Gemini Hub 启动异常"
    alert.informativeText = msg
    alert.addButton(withTitle: "知道了")
    alert.runModal()
  }
}

let app = NSApplication.shared
let delegate = GeminiHubAppDelegate()
app.delegate = delegate
app.run()
