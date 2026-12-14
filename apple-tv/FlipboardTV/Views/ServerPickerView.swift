import SwiftUI

/// Lists Flipboard servers found on the network, Plex-style, with a manual
/// address fallback for networks where Bonjour is blocked.
struct ServerPickerView: View {
    @Environment(AppModel.self) private var model
    @Environment(\.dismiss) private var dismiss
    @State private var address = ""
    @State private var name = ""

    var body: some View {
        NavigationStack {
            List {
                Section {
                    if model.browser.servers.isEmpty {
                        HStack(spacing: 20) {
                            ProgressView()
                            Text("Searching… Make sure flipboardd is running on your Mac and this Apple TV is on the same network.")
                                .foregroundStyle(.secondary)
                        }
                    }
                    ForEach(model.browser.servers) { server in
                        Button {
                            model.choose(server)
                        } label: {
                            HStack {
                                Image(systemName: "rectangle.split.3x1")
                                Text(server.name)
                                Spacer()
                                if server.id == model.savedServerID {
                                    Image(systemName: "checkmark")
                                }
                            }
                        }
                    }
                } header: {
                    Text("Servers on your network")
                }

                Section {
                    TextField("192.168.1.20:3547", text: $address)
                        .keyboardType(.URL)
                        .onSubmit { connectManually() }
                    Button("Connect") { connectManually() }
                        .disabled(address.trimmingCharacters(in: .whitespaces).isEmpty)
                } header: {
                    Text("Or enter an address")
                }

                Section {
                    TextField("Apple TV", text: $name)
                        .onSubmit { saveName() }
                } header: {
                    Text("Name of this TV (shown in the admin page)")
                }
            }
            .navigationTitle("Choose a Clatterbox Server")
        }
        .onAppear {
            address = model.manualAddress ?? ""
            name = model.displayName
        }
        .onDisappear { saveName() }
        .onExitCommand { dismiss() }
    }

    private func connectManually() {
        saveName()
        model.connect(address: address)
    }

    private func saveName() {
        let trimmed = name.trimmingCharacters(in: .whitespaces)
        if !trimmed.isEmpty, trimmed != model.displayName { model.setDisplayName(trimmed) }
    }
}
