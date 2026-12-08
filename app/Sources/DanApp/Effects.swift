import AppKit
import SwiftUI

/// The Siri-like colors used for glows and the orb.
enum Palette {
    static let blue = Color(red: 0.33, green: 0.55, blue: 1.0)
    static let purple = Color(red: 0.62, green: 0.38, blue: 1.0)
    static let pink = Color(red: 1.0, green: 0.36, blue: 0.69)
    static let orange = Color(red: 1.0, green: 0.62, blue: 0.27)
    static let cyan = Color(red: 0.27, green: 0.86, blue: 1.0)
    static let red = Color(red: 1.0, green: 0.27, blue: 0.36)

    /// A loop of colors (first == last) for angular gradients.
    static let siri: [Color] = [blue, purple, pink, orange, cyan, blue]
    static let listening: [Color] = [red, pink, orange, purple, red]
    static let warning: [Color] = [orange, red, orange, pink, orange]

    static var accentGradient: LinearGradient {
        LinearGradient(gradient: Gradient(colors: [pink, purple, blue]), startPoint: .topLeading, endPoint: .bottomTrailing)
    }
}

/// An animated orb of light. It drifts slowly when idle, swirls while a
/// message is spoken and pulses with your voice while listening.
struct OrbView: View {
    enum Mode {
        case idle, speaking, listening
    }

    var mode: Mode
    var level: Float = 0

    var body: some View {
        TimelineView(.animation) { context in
            let t = context.date.timeIntervalSinceReferenceDate
            let speed: Double = mode == .idle ? 35 : 150
            let pulse: CGFloat = {
                switch mode {
                case .idle: return 0.03 * CGFloat(sin(t * 1.6))
                case .speaking: return 0.09 * CGFloat(sin(t * 7.5)) + 0.04 * CGFloat(sin(t * 13))
                case .listening: return CGFloat(min(level, 1)) * 0.35
                }
            }()
            let colors = mode == .listening ? Palette.listening : Palette.siri
            ZStack {
                Circle()
                    .fill(AngularGradient(gradient: Gradient(colors: colors), center: .center, angle: .degrees(t * speed)))
                    .blur(radius: 3)
                Circle()
                    .fill(AngularGradient(gradient: Gradient(colors: colors.reversed()), center: .center, angle: .degrees(-t * speed * 0.7)))
                    .scaleEffect(0.78)
                    .blur(radius: 6)
                    .blendMode(.plusLighter)
                    .opacity(0.9)
                Circle()
                    .fill(RadialGradient(gradient: Gradient(colors: [Color.white.opacity(0.95), Color.white.opacity(0)]), center: .center, startRadius: 0, endRadius: 14))
                    .scaleEffect(0.55 + pulse)
            }
            .clipShape(Circle())
            .scaleEffect(1 + pulse * 0.4)
        }
    }
}

/// A rounded border whose rainbow gradient slowly rotates.
struct GlowBorder: View {
    var cornerRadius: CGFloat
    var lineWidth: CGFloat
    var colors: [Color] = Palette.siri

    var body: some View {
        TimelineView(.animation) { context in
            let t = context.date.timeIntervalSinceReferenceDate
            RoundedRectangle(cornerRadius: cornerRadius, style: .continuous)
                .strokeBorder(AngularGradient(gradient: Gradient(colors: colors), center: .center, angle: .degrees(t * 75)), lineWidth: lineWidth)
        }
    }
}

/// A brief colorful glow around the edges of the screen (optional).
@MainActor
enum EdgeGlow {
    private static var window: NSWindow?
    private static var generation = 0

    static func flash(duration: TimeInterval = 1.6) {
        guard let screen = NSScreen.main else { return }
        let window = Self.window ?? makeWindow()
        Self.window = window
        generation += 1
        let current = generation
        window.setFrame(screen.frame, display: false)
        window.contentView = NSHostingView(rootView: EdgeGlowView())
        window.alphaValue = 0
        window.orderFrontRegardless()
        Task { @MainActor in
            await fade(window, to: 1, duration: 0.35)
            try? await Task.sleep(nanoseconds: UInt64(duration * 1_000_000_000))
            guard current == generation else { return }
            await fade(window, to: 0, duration: 0.6)
            guard current == generation else { return }
            window.orderOut(nil)
            window.contentView = nil
        }
    }

    private static func makeWindow() -> NSWindow {
        let window = NSWindow(contentRect: .zero, styleMask: [.borderless], backing: .buffered, defer: false)
        window.isOpaque = false
        window.backgroundColor = .clear
        window.hasShadow = false
        window.ignoresMouseEvents = true
        window.level = .statusBar
        window.isReleasedWhenClosed = false
        window.collectionBehavior = [.canJoinAllSpaces, .fullScreenAuxiliary, .stationary, .ignoresCycle]
        return window
    }
}

/// Animates a window's opacity and returns when the animation has finished.
@MainActor
func fade(_ window: NSWindow, to alpha: CGFloat, duration: TimeInterval) async {
    await NSAnimationContext.runAnimationGroup { context in
        context.duration = duration
        window.animator().alphaValue = alpha
    }
}

private struct EdgeGlowView: View {
    var body: some View {
        TimelineView(.animation) { context in
            let t = context.date.timeIntervalSinceReferenceDate
            let gradient = AngularGradient(gradient: Gradient(colors: Palette.siri), center: .center, angle: .degrees(t * 90))
            ZStack {
                Rectangle().strokeBorder(gradient, lineWidth: 14).blur(radius: 26)
                Rectangle().strokeBorder(gradient, lineWidth: 4).blur(radius: 5)
            }
        }
        .ignoresSafeArea()
    }
}
