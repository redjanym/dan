import AppKit
import DanKit
import SwiftUI

@main
struct DanApp: App {
    @NSApplicationDelegateAdaptor(AppDelegate.self) private var appDelegate

    var body: some Scene {
        // Dan lives in the menu bar; this scene only backs ⌘, when the
        // popover is focused.
        Settings {
            SettingsView()
                .environmentObject(appDelegate.model)
                .frame(width: 460, height: 560)
        }
    }
}

@MainActor
final class AppDelegate: NSObject, NSApplicationDelegate {
    let model = AppModel()
    private var statusItem: StatusItemController?
    private var notice: NoticeController?
    private var hotKey: HotKey?
    private var hotKeyPreset: HotKeyPreset?
    private var defaultsObserver: NSObjectProtocol?

    func applicationDidFinishLaunching(_ notification: Notification) {
        NSApp.setActivationPolicy(.accessory)
        let model = self.model

        let statusItem = StatusItemController(model: model)
        self.statusItem = statusItem
        let notice = NoticeController(model: model) { [weak statusItem] in statusItem?.anchorRect }
        self.notice = notice

        model.onAnnounce = { [weak notice] message in notice?.show(messageID: message.id) }
        model.onDismiss = { [weak notice] id in notice?.dismiss(ifShowing: id) }
        // The popover has its own listening bar and problem line, so the
        // notice only appears while the popover is closed.
        model.onListening = { [weak notice, weak statusItem] messageID in
            guard statusItem?.isPopoverShown != true else { return }
            notice?.show(messageID: messageID)
        }
        model.onProblem = { [weak notice, weak statusItem] text, settings in
            guard statusItem?.isPopoverShown != true else { return }
            notice?.show(problem: text, settings: settings)
        }
        statusItem.onPopoverShown = { [weak notice] in
            notice?.hide()
            model.popoverOpened()
        }
        // Closing the popover (or a permission prompt taking focus) mustn't
        // hide an ongoing voice reply: carry on in the notice.
        statusItem.onPopoverClosed = { [weak notice] in
            guard model.isListening else { return }
            notice?.show(messageID: model.recordingDestination?.messageID)
        }

        if case .alreadyRunning? = model.start() {
            let alert = NSAlert()
            alert.messageText = "Dan is already running"
            alert.informativeText = "Look for the waveform icon in your menu bar."
            alert.runModal()
            NSApp.terminate(nil)
            return
        }

        applyHotKey()
        defaultsObserver = NotificationCenter.default.addObserver(
            forName: UserDefaults.didChangeNotification, object: nil, queue: .main
        ) { [weak self] _ in
            Task { @MainActor in self?.applyHotKey() }
        }
    }

    func applicationWillTerminate(_ notification: Notification) {
        model.stop()
    }

    private func applyHotKey() {
        let preset = Preferences.hotKey
        guard preset != hotKeyPreset else { return }
        hotKeyPreset = preset
        hotKey = nil
        guard let combo = preset.combo else { return }
        hotKey = HotKey(keyCode: combo.keyCode, modifiers: combo.modifiers) { [weak self] in
            self?.model.toggleRecording()
        }
    }
}
