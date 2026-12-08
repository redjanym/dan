import AppKit
import Combine
import DanKit
import SwiftUI

/// The menu bar icon and its popover.
@MainActor
final class StatusItemController: NSObject, NSPopoverDelegate {
    var onPopoverShown: (@MainActor () -> Void)?
    var onPopoverClosed: (@MainActor () -> Void)?

    private let statusItem: NSStatusItem
    private let popover = NSPopover()
    private let model: AppModel
    private var cancellables: Set<AnyCancellable> = []
    private var currentSymbol = ""

    init(model: AppModel) {
        self.model = model
        statusItem = NSStatusBar.system.statusItem(withLength: NSStatusItem.squareLength)
        super.init()

        popover.behavior = .transient
        popover.animates = true
        popover.delegate = self
        popover.contentViewController = NSHostingController(rootView: PopoverView().environmentObject(model))
        popover.contentSize = NSSize(width: PopoverView.width, height: PopoverView.height)

        if let button = statusItem.button {
            button.target = self
            button.action = #selector(handleClick(_:))
            button.sendAction(on: [.leftMouseUp, .rightMouseUp])
            button.imagePosition = .imageOnly
        }

        model.objectWillChange
            .receive(on: RunLoop.main)
            .sink { [weak self] _ in self?.refresh() }
            .store(in: &cancellables)
        refresh()
    }

    /// The icon's frame in screen coordinates, for placing notices under it.
    var anchorRect: NSRect? {
        statusItem.button?.window?.frame
    }

    // MARK: - Clicks

    @objc private func handleClick(_ sender: NSStatusBarButton) {
        if NSApp.currentEvent?.type == .rightMouseUp {
            showMenu()
        } else {
            togglePopover()
        }
    }

    func togglePopover() {
        guard let button = statusItem.button else { return }
        if popover.isShown {
            popover.performClose(nil)
            return
        }
        NSApp.activate(ignoringOtherApps: true)
        popover.show(relativeTo: button.bounds, of: button, preferredEdge: .minY)
        popover.contentViewController?.view.window?.makeKey()
    }

    var isPopoverShown: Bool { popover.isShown }

    func popoverDidShow(_ notification: Notification) {
        onPopoverShown?()
    }

    func popoverDidClose(_ notification: Notification) {
        onPopoverClosed?()
    }

    private func showMenu() {
        let menu = NSMenu()
        addItem(to: menu, "Play Latest Message", #selector(playLatest), enabled: !model.inbox.messages.isEmpty)
        let voiceTitle = model.isRecording ? "Send Reply"
            : model.isListening ? "Cancel Voice Reply"
            : "Reply by Voice  \(Preferences.hotKey == .off ? "" : Preferences.hotKey.label)"
        addItem(to: menu, voiceTitle, #selector(toggleRecording), enabled: model.isListening || model.inbox.replyDestination() != nil)
        if model.speech.speakingID != nil {
            addItem(to: menu, "Stop Speaking", #selector(stopSpeaking))
        }
        menu.addItem(.separator())
        let autoPlay = addItem(to: menu, "Play Messages as They Arrive", #selector(toggleAutoPlay))
        autoPlay.state = Preferences.autoPlay ? .on : .off
        addItem(to: menu, "Open Dan", #selector(openPopover))
        addItem(to: menu, "Settings…", #selector(openSettings))
        menu.addItem(.separator())
        menu.addItem(withTitle: "Quit Dan", action: #selector(NSApplication.terminate(_:)), keyEquivalent: "q")

        statusItem.menu = menu
        statusItem.button?.performClick(nil)
        statusItem.menu = nil
    }

    @discardableResult
    private func addItem(to menu: NSMenu, _ title: String, _ action: Selector, enabled: Bool = true) -> NSMenuItem {
        let item = NSMenuItem(title: title, action: enabled ? action : nil, keyEquivalent: "")
        item.target = self
        item.isEnabled = enabled
        menu.addItem(item)
        return item
    }

    @objc private func playLatest() { model.playLatest() }
    @objc private func toggleRecording() { model.toggleRecording() }
    @objc private func stopSpeaking() { model.stopSpeaking() }
    @objc private func openPopover() {
        model.showingSettings = false
        if !popover.isShown { togglePopover() }
    }
    @objc private func openSettings() {
        model.showingSettings = true
        if !popover.isShown { togglePopover() }
    }
    @objc private func toggleAutoPlay() {
        Preferences.defaults.set(!Preferences.autoPlay, forKey: PrefKey.autoPlay)
    }

    // MARK: - Icon

    private func refresh() {
        guard let button = statusItem.button else { return }
        let state = model.iconState
        let symbol: String
        let tint: NSColor?
        switch state {
        case .offline, .idle:
            symbol = "waveform.circle"
            tint = nil
        case .unread:
            symbol = "waveform.circle.fill"
            tint = .systemPink
        case .speaking:
            symbol = "speaker.wave.2.circle.fill"
            tint = .systemPurple
        case .listening:
            symbol = "mic.circle.fill"
            tint = .systemRed
        }
        if symbol != currentSymbol {
            let image = NSImage(systemSymbolName: symbol, accessibilityDescription: "Dan")
                ?? NSImage(systemSymbolName: "circle", accessibilityDescription: "Dan")
            image?.isTemplate = true
            button.image = image
            currentSymbol = symbol
        }
        button.contentTintColor = tint
        button.appearsDisabled = state == .offline
        button.toolTip = model.statusSummary
    }
}
