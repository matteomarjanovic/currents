import SwiftUI

enum OrganizeImageEdit: String, Identifiable {
    case alt = "Alt text", attribution = "Attribution", webSource = "Source URL", source = "AT Protocol source", labels = "Content labels"
    var id: String { rawValue }
}

struct OrganizeImageEditor: View {
    let save: Save
    let field: OrganizeImageEdit
    let onSave: (Save) -> Void

    @Environment(Session.self) private var session
    @Environment(\.dismiss) private var dismiss
    @State private var alt: String
    @State private var credit: String
    @State private var license: String
    @State private var url: String
    @State private var recordURI: String
    @State private var recordCID: String
    @State private var labels: Set<String> = []
    @State private var busy = false
    @State private var problem: String?

    init(save: Save, field: OrganizeImageEdit, onSave: @escaping (Save) -> Void) {
        self.save = save
        self.field = field
        self.onSave = onSave
        let attribution = save.viewer?.attribution ?? save.content.attribution
        _alt = State(initialValue: save.content.alt ?? "")
        _credit = State(initialValue: attribution?.credit ?? "")
        _license = State(initialValue: attribution?.license ?? "")
        _url = State(initialValue: (field == .webSource ? save.originUrl : attribution?.url) ?? "")
        _recordURI = State(initialValue: save.originAtprotoRef?.uri ?? "")
        _recordCID = State(initialValue: save.originAtprotoRef?.cid ?? "")
    }

    var body: some View {
        Form {
            switch field {
            case .alt:
                Section {
                    TextField("Describe the image", text: $alt, axis: .vertical)
                        .lineLimit(5)
                        .accessibilityIdentifier("organizeImageAltInput")
                } footer: {
                    Text("Alt text describes the image for people using a screen reader.")
                }
            case .attribution:
                Section {
                    TextField("Credit", text: $credit)
                    TextField("License", text: $license)
                    TextField("Attribution URL", text: $url).keyboardType(.URL)
                        .autocorrectionDisabled().textInputAutocapitalization(.never)
                } footer: {
                    Text("Attribution applies to your copies of this image.")
                }
            case .webSource:
                Section {
                    TextField("https://example.com", text: $url)
                        .keyboardType(.URL).autocorrectionDisabled().textInputAutocapitalization(.never)
                } footer: {
                    Text("This link applies only to this save. Clear the field to remove it.")
                }
            case .source:
                Section {
                    TextField("Record URI", text: $recordURI).autocorrectionDisabled().textInputAutocapitalization(.never)
                    TextField("Record CID", text: $recordCID).autocorrectionDisabled().textInputAutocapitalization(.never)
                } footer: {
                    Text("Enter the URI and CID of the source record. Clear both fields to remove the source.")
                }
            case .labels:
                Section {
                    labelToggle("Porn", value: "porn")
                    labelToggle("Sexual", value: "sexual")
                    labelToggle("Nudity", value: "nudity")
                    labelToggle("Graphic", value: "graphic-media")
                    labelToggle("AI-generated", value: "currents-ai-generated")
                } footer: {
                    Text("Labels apply to every copy of this image. You can add labels here.")
                }
            }
            if let problem { Text(problem) }
        }
        .disabled(busy)
        .navigationTitle(field.rawValue).inlineTitle()
        .toolbar {
            ToolbarItem(placement: .cancellationAction) { Button("Cancel") { dismiss() }.disabled(busy) }
            ToolbarItem(placement: .confirmationAction) {
                Button(field == .labels ? "Add" : "Save") { Task { await submit() } }
                    .sheetConfirmationStyle().disabled(busy || (field == .labels && labels.isEmpty))
            }
        }
        .interactiveDismissDisabled(busy)
    }

    private func labelToggle(_ title: String, value: String) -> some View {
        let existing = save.labels?.contains(where: { $0.val == value }) == true
        return Toggle(title, isOn: Binding(get: { existing || labels.contains(value) }, set: { enabled in
            if enabled { labels.insert(value) } else { labels.remove(value) }
        })).disabled(existing)
    }

    private func submit() async {
        guard !busy, let viewer = session.viewer else { return }
        busy = true
        problem = nil
        defer { busy = false }
        do {
            var updated = save
            switch field {
            case .alt:
                let text = alt.trimmingCharacters(in: .whitespacesAndNewlines)
                try await session.api.updateSaveField("alt", value: text, uri: save.uri, viewerDID: viewer.did)
                updated.content.alt = text
            case .attribution:
                guard let cid = save.content.blobCid else { return }
                let name = credit.trimmingCharacters(in: .whitespacesAndNewlines)
                let terms = license.trimmingCharacters(in: .whitespacesAndNewlines)
                let link = url.trimmingCharacters(in: .whitespacesAndNewlines)
                try await session.api.updateAttribution(blobCID: cid, credit: name, license: terms, url: link)
                updated.viewer = Save.Viewer(saves: save.viewer?.saves,
                    attribution: ImageContent.Attribution(credit: name, license: terms, url: link))
            case .webSource:
                let link = url.trimmingCharacters(in: .whitespacesAndNewlines)
                if !link.isEmpty {
                    guard link.utf8.count <= 2000, !link.contains(" "), let parsed = URL(string: link),
                          ["http", "https"].contains(parsed.scheme?.lowercased() ?? ""),
                          !(parsed.host ?? "").isEmpty else {
                        problem = "Enter a valid HTTP or HTTPS URL up to 2,000 bytes long."
                        return
                    }
                }
                updated.originUrl = link.isEmpty ? nil : link
                try await session.api.updateSaveURL(updated.originUrl, uri: save.uri, viewerDID: viewer.did)
            case .source:
                let uri = recordURI.trimmingCharacters(in: .whitespacesAndNewlines)
                let cid = recordCID.trimmingCharacters(in: .whitespacesAndNewlines)
                guard (uri.isEmpty && cid.isEmpty) || (uri.hasPrefix("at://did:") && !cid.isEmpty) else {
                    problem = "Enter a record URI with a DID and its record CID."
                    return
                }
                let ref = uri.isEmpty ? nil : Save.RecordRef(uri: uri, cid: cid)
                try await session.api.updateSaveSource(ref, uri: save.uri, viewerDID: viewer.did)
                updated.originAtprotoRef = ref
            case .labels:
                let added = labels.sorted()
                try await session.api.updateSaveField("labels", value: added.joined(separator: ","), uri: save.uri, viewerDID: viewer.did)
                updated.labels = (save.labels ?? []) + added.map { Save.MediaLabel(val: $0) }
            }
            onSave(updated)
            dismiss()
        } catch { problem = session.message(for: error) }
    }
}
