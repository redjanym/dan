import AVFoundation
import DanKit
import Speech
import SwiftUI

struct SettingsView: View {
    @EnvironmentObject private var model: AppModel

    @AppStorage(PrefKey.autoPlay) private var autoPlay = true
    @AppStorage(PrefKey.holdWhileMicInUse) private var holdWhileMicInUse = true
    @AppStorage(PrefKey.announceSession) private var announceSession = false
    @AppStorage(PrefKey.chime) private var chime = true
    @AppStorage(PrefKey.voice) private var voice = ""
    @AppStorage(PrefKey.speechRate) private var speechRate = 0.52
    @AppStorage(PrefKey.autoSend) private var autoSend = true
    @AppStorage(PrefKey.silenceSeconds) private var silenceSeconds = 1.8
    @AppStorage(PrefKey.recognitionLocale) private var recognitionLocale = ""
    @AppStorage(PrefKey.hotKey) private var hotKey = HotKeyPreset.controlOptionCommandD.rawValue
    @AppStorage(PrefKey.edgeGlow) private var edgeGlow = false
    @AppStorage(PrefKey.noticeSeconds) private var noticeSeconds = 8.0

    @State private var voices: [PickerOption] = []
    @State private var locales: [PickerOption] = []
    @State private var launchAtLogin = LoginItem.isEnabled
    @State private var loginError: String?
    @State private var microphoneStatus = AVCaptureDevice.authorizationStatus(for: .audio)
    @State private var speechStatus = SFSpeechRecognizer.authorizationStatus()

    var body: some View {
        Form {
            Section("Listening") {
                Toggle("Play messages as they arrive", isOn: $autoPlay)
                Toggle("Hold playback while the microphone is in use (calls)", isOn: $holdWhileMicInUse)
                    .disabled(!autoPlay)
                Toggle("Say which session a message comes from", isOn: $announceSession)
                Toggle("Play a sound for new messages", isOn: $chime)
                Picker("Voice", selection: $voice) {
                    Text("Best available").tag("")
                    ForEach(voices) { option in
                        Text(option.label).tag(option.id)
                    }
                }
                HStack {
                    Text("Speed")
                    Slider(value: $speechRate, in: 0.38...0.65)
                    Button("Test") { model.testVoice() }
                }
                Text("Tip: download Premium or Enhanced voices in System Settings › Accessibility › Spoken Content for the most natural speech.")
                    .font(.caption)
                    .foregroundColor(.secondary)
            }

            Section("Replying") {
                Toggle("Send automatically when I stop talking", isOn: $autoSend)
                if autoSend {
                    HStack {
                        Text("Pause before sending")
                        Slider(value: $silenceSeconds, in: 1...4, step: 0.2)
                        Text(String(format: "%.1fs", silenceSeconds))
                            .monospacedDigit()
                            .frame(width: 36, alignment: .trailing)
                    }
                }
                Picker("Voice reply shortcut", selection: $hotKey) {
                    ForEach(HotKeyPreset.allCases) { preset in
                        Text(preset.label).tag(preset.rawValue)
                    }
                }
                Picker("Recognition language", selection: $recognitionLocale) {
                    Text("System language").tag("")
                    ForEach(locales) { option in
                        Text(option.label).tag(option.id)
                    }
                }
            }

            Section("Notifications") {
                HStack {
                    Text("Keep notices on screen")
                    Slider(value: $noticeSeconds, in: 4...20, step: 1)
                    Text("\(Int(noticeSeconds))s")
                        .monospacedDigit()
                        .frame(width: 30, alignment: .trailing)
                }
                Toggle("Glow around the screen for new messages", isOn: $edgeGlow)
            }

            Section("Permissions") {
                PermissionRow(title: "Microphone", granted: microphoneStatus == .authorized, denied: microphoneStatus == .denied || microphoneStatus == .restricted)
                PermissionRow(title: "Speech recognition", granted: speechStatus == .authorized, denied: speechStatus == .denied || speechStatus == .restricted)
                HStack {
                    Button("Allow Access") {
                        Task {
                            _ = await VoiceRecorder.requestPermissions()
                            refreshPermissions()
                        }
                    }
                    Button("Open Privacy Settings") {
                        if let url = URL(string: "x-apple.systempreferences:com.apple.preference.security?Privacy_Microphone") {
                            NSWorkspace.shared.open(url)
                        }
                    }
                }
            }

            Section("General") {
                Toggle("Open Dan at login", isOn: $launchAtLogin)
                    .onChange(of: launchAtLogin) { enabled in
                        loginError = LoginItem.set(enabled)
                        if loginError != nil { launchAtLogin = LoginItem.isEnabled }
                    }
                if let loginError {
                    Text(loginError).font(.caption).foregroundColor(.orange)
                }
                LabeledContent("Socket") {
                    Text(model.socketPath)
                        .font(.system(size: 11, design: .monospaced))
                        .textSelection(.enabled)
                        .lineLimit(1)
                        .truncationMode(.middle)
                }
                LabeledContent("Version", value: AppInfo.version)
                Link("Documentation and source code", destination: URL(string: "https://github.com/redjanym/dan")!)
            }
        }
        .formStyle(.grouped)
        .onAppear {
            if voices.isEmpty { voices = Voices.options() }
            if locales.isEmpty { locales = RecognitionLocales.options() }
            refreshPermissions()
            launchAtLogin = LoginItem.isEnabled
        }
    }

    private func refreshPermissions() {
        microphoneStatus = AVCaptureDevice.authorizationStatus(for: .audio)
        speechStatus = SFSpeechRecognizer.authorizationStatus()
    }
}

private struct PermissionRow: View {
    let title: String
    let granted: Bool
    let denied: Bool

    var body: some View {
        HStack {
            Text(title)
            Spacer()
            if granted {
                Label("Allowed", systemImage: "checkmark.circle.fill").foregroundColor(.green)
            } else if denied {
                Label("Denied", systemImage: "xmark.circle.fill").foregroundColor(.orange)
            } else {
                Label("Not asked yet", systemImage: "questionmark.circle").foregroundColor(.secondary)
            }
        }
        .font(.callout)
    }
}
