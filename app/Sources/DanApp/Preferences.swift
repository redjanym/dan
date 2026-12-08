import AVFoundation
import Carbon.HIToolbox
import DanKit
import Foundation
import Speech

/// UserDefaults keys. Views bind to them with @AppStorage.
enum PrefKey {
    static let autoPlay = "autoPlay"
    static let holdWhileMicInUse = "holdWhileMicInUse"
    static let announceSession = "announceSession"
    static let chime = "chime"
    static let voice = "voiceIdentifier"
    static let speechRate = "speechRate"
    static let autoSend = "autoSendOnSilence"
    static let silenceSeconds = "silenceSeconds"
    static let recognitionLocale = "recognitionLocale"
    static let hotKey = "hotKey"
    static let edgeGlow = "edgeGlow"
    static let noticeSeconds = "noticeSeconds"
    static let socketPath = "socketPath"
}

/// Typed access to the settings.
enum Preferences {
    static var defaults: UserDefaults { .standard }

    static func registerDefaults() {
        defaults.register(defaults: [
            PrefKey.autoPlay: true,
            PrefKey.holdWhileMicInUse: true,
            PrefKey.announceSession: false,
            PrefKey.chime: true,
            PrefKey.voice: "",
            PrefKey.speechRate: 0.52,
            PrefKey.autoSend: true,
            PrefKey.silenceSeconds: 1.8,
            PrefKey.recognitionLocale: "",
            PrefKey.hotKey: HotKeyPreset.controlOptionCommandD.rawValue,
            PrefKey.edgeGlow: false,
            PrefKey.noticeSeconds: 8.0,
        ])
    }

    static var autoPlay: Bool { defaults.bool(forKey: PrefKey.autoPlay) }
    static var holdWhileMicInUse: Bool { defaults.bool(forKey: PrefKey.holdWhileMicInUse) }
    static var announceSession: Bool { defaults.bool(forKey: PrefKey.announceSession) }
    static var chime: Bool { defaults.bool(forKey: PrefKey.chime) }
    static var voiceIdentifier: String { defaults.string(forKey: PrefKey.voice) ?? "" }
    static var speechRate: Double { defaults.double(forKey: PrefKey.speechRate) }
    static var autoSend: Bool { defaults.bool(forKey: PrefKey.autoSend) }
    static var silenceSeconds: Double { max(0.8, defaults.double(forKey: PrefKey.silenceSeconds)) }
    static var recognitionLocale: String { defaults.string(forKey: PrefKey.recognitionLocale) ?? "" }
    static var edgeGlow: Bool { defaults.bool(forKey: PrefKey.edgeGlow) }
    static var noticeSeconds: Double { max(3, defaults.double(forKey: PrefKey.noticeSeconds)) }

    static var hotKey: HotKeyPreset {
        HotKeyPreset(rawValue: defaults.string(forKey: PrefKey.hotKey) ?? "") ?? .controlOptionCommandD
    }

    /// Where to listen: a custom path from the defaults (`defaults write
    /// io.github.redjanym.dan socketPath …`), $DAN_SOCKET, or ~/.dan/dan.sock.
    static var socketPath: String {
        if let custom = defaults.string(forKey: PrefKey.socketPath), !custom.isEmpty {
            return (custom as NSString).expandingTildeInPath
        }
        return SocketLocation.defaultPath()
    }
}

/// Global shortcuts for "reply by voice".
enum HotKeyPreset: String, CaseIterable, Identifiable {
    case off
    case controlOptionCommandD
    case optionShiftR
    case controlShiftSpace

    var id: String { rawValue }

    var label: String {
        switch self {
        case .off: return "Off"
        case .controlOptionCommandD: return "⌃⌥⌘D"
        case .optionShiftR: return "⌥⇧R"
        case .controlShiftSpace: return "⌃⇧Space"
        }
    }

    var combo: (keyCode: UInt32, modifiers: UInt32)? {
        switch self {
        case .off:
            return nil
        case .controlOptionCommandD:
            return (UInt32(kVK_ANSI_D), UInt32(controlKey | optionKey | cmdKey))
        case .optionShiftR:
            return (UInt32(kVK_ANSI_R), UInt32(optionKey | shiftKey))
        case .controlShiftSpace:
            return (UInt32(kVK_Space), UInt32(controlKey | shiftKey))
        }
    }
}

struct PickerOption: Identifiable, Hashable {
    let id: String
    let label: String
}

/// Text-to-speech voices.
enum Voices {
    /// The chosen voice, or the best installed voice for the system language.
    static func selected() -> AVSpeechSynthesisVoice? {
        let id = Preferences.voiceIdentifier
        if !id.isEmpty, let voice = AVSpeechSynthesisVoice(identifier: id) {
            return voice
        }
        return bestDefault()
    }

    static func bestDefault() -> AVSpeechSynthesisVoice? {
        let language = AVSpeechSynthesisVoice.currentLanguageCode()
        let preferred = ["Ava", "Zoe", "Samantha", "Evan", "Nathan", "Allison", "Tom", "Susan", "Daniel", "Karen", "Moira", "Serena"]
        let candidates = AVSpeechSynthesisVoice.speechVoices().filter { $0.language == language }
        let best = candidates.sorted { a, b in
            if a.quality != b.quality { return a.quality.rawValue > b.quality.rawValue }
            let ia = preferred.firstIndex { a.name.hasPrefix($0) } ?? Int.max
            let ib = preferred.firstIndex { b.name.hasPrefix($0) } ?? Int.max
            if ia != ib { return ia < ib }
            return a.name < b.name
        }.first
        return best ?? AVSpeechSynthesisVoice(language: language)
    }

    /// Voices for the system language and English, best quality first.
    static func options() -> [PickerOption] {
        let system = String(AVSpeechSynthesisVoice.currentLanguageCode().prefix(2))
        return AVSpeechSynthesisVoice.speechVoices()
            .filter { $0.language.hasPrefix(system) || $0.language.hasPrefix("en") }
            .sorted { a, b in
                if a.quality != b.quality { return a.quality.rawValue > b.quality.rawValue }
                if a.language != b.language { return a.language < b.language }
                return a.name < b.name
            }
            .map { voice in
                let quality: String
                switch voice.quality {
                case .premium: quality = " · Premium"
                case .enhanced: quality = " · Enhanced"
                default: quality = ""
                }
                return PickerOption(id: voice.identifier, label: "\(voice.name) (\(voice.language))\(quality)")
            }
    }
}

/// Speech recognition languages.
enum RecognitionLocales {
    static func options() -> [PickerOption] {
        SFSpeechRecognizer.supportedLocales()
            .map { locale in
                PickerOption(
                    id: locale.identifier,
                    label: Locale.current.localizedString(forIdentifier: locale.identifier) ?? locale.identifier)
            }
            .sorted { $0.label < $1.label }
    }
}
