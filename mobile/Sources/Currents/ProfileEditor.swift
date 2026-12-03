import SwiftUI
import SkipKit

struct ProfileEditor: View {
    let viewerDID: String
    @Environment(Session.self) private var session
    @Environment(\.dismiss) private var dismiss
    @State private var profile: Actor?
    @State private var displayName = ""
    @State private var description = ""
    @State private var pronouns = ""
    @State private var website = ""
    @State private var avatar: URL?
    @State private var banner: URL?
    @State private var removeAvatar = false
    @State private var removeBanner = false
    @State private var saving = false
    @State private var problem: String?

    var body: some View {
        Form {
            if let profile {
                Section {
                    LabeledContent("Handle", value: "@" + profile.handle)
                    TextField("Display name", text: $displayName)
                    TextField("Pronouns", text: $pronouns)
                    TextField("Website", text: $website)
                        .textInputAutocapitalization(.never).autocorrectionDisabled()
                    TextField("Description", text: $description, axis: .vertical)
                        #if SKIP
                        .lineLimit(6)
                        #else
                        .lineLimit(3...6)
                        #endif
                }
                ProfilePhotoField(title: "Profile photo", current: profile.avatar, avatar: true,
                                  selected: $avatar, removed: $removeAvatar)
                ProfilePhotoField(title: "Banner", current: profile.banner, avatar: false,
                                  selected: $banner, removed: $removeBanner)
                if saving { ProgressView("Saving profile") }
                if let problem { Text(problem) }
            } else if let problem {
                Text(problem)
                Button("Try again") { Task { await load() } }
            } else {
                ProgressView("Loading profile")
            }
        }
        .disabled(saving)
        .navigationTitle("Edit profile").inlineTitle()
        .toolbar {
            ToolbarItem(placement: .cancellationAction) { Button("Cancel") { dismiss() }.disabled(saving) }
            ToolbarItem(placement: .confirmationAction) {
                Button("Save") { Task { await save() } }
                    .sheetConfirmationStyle().disabled(saving || profile == nil)
            }
        }
        .interactiveDismissDisabled(saving)
        .task { if profile == nil { await load() } }
    }

    private func load() async {
        problem = nil
        do {
            let current = try await session.api.profile(viewerDID)
            try Task.checkCancellation()
            displayName = current.displayName ?? ""
            description = current.description ?? ""
            pronouns = current.pronouns ?? ""
            website = current.website ?? ""
            profile = current
        } catch {
            if !Task.isCancelled { problem = session.message(for: error) }
        }
    }

    private func save() async {
        guard !saving, let profile, session.viewer?.did == viewerDID else { return }
        let name = displayName.trimmingCharacters(in: .whitespacesAndNewlines)
        let bio = description.trimmingCharacters(in: .whitespacesAndNewlines)
        let pronouns = pronouns.trimmingCharacters(in: .whitespacesAndNewlines)
        let website = website.trimmingCharacters(in: .whitespacesAndNewlines)
        for (field, value, limit) in [("Display name", name, 64), ("Pronouns", pronouns, 20), ("Description", bio, 256)] {
            if value.count > limit || value.utf8.count > limit * 10 {
                problem = "\(field) must be \(limit) characters or fewer."
                return
            }
        }
        if !website.isEmpty && website != profile.website {
            guard let url = URL(string: website), let scheme = url.scheme?.lowercased(),
                  (scheme == "http" || scheme == "https"), url.host != nil else {
                problem = "Enter a website URL that starts with https:// or http://."
                return
            }
        }

        var fields = ["displayName": name, "description": bio, "pronouns": pronouns, "website": website]
        if removeAvatar { fields["removeAvatar"] = "true" }
        if removeBanner { fields["removeBanner"] = "true" }
        var photos: [String: URL] = [:]
        if let avatar { photos["avatar"] = avatar }
        if let banner { photos["banner"] = banner }
        saving = true
        problem = nil
        defer { saving = false }
        do {
            let updated = try await session.api.updateProfile(fields: fields, photos: photos)
            if session.viewer?.did == viewerDID { session.viewer = updated }
            dismiss()
        } catch {
            problem = session.message(for: error)
        }
    }
}

private struct ProfilePhotoField: View {
    let title: String
    let current: String?
    let avatar: Bool
    @Binding var selected: URL?
    @Binding var removed: Bool
    @State private var picking = false

    var body: some View {
        Section(title) {
            if selected != nil {
                Label("New photo selected", systemImage: "photo")
            } else if !removed, let current, let url = URL(string: current), url.scheme == "https" {
                AsyncImage(url: url) { image in
                    image.resizable().scaledToFill()
                } placeholder: { CurrentsStyle.muted }
                    .frame(width: avatar ? 64.0 : nil, height: avatar ? 64.0 : 100.0)
                    .clipShape(RoundedRectangle(cornerRadius: avatar ? 32.0 : 8.0))
                    .accessibilityHidden(true)
            }
            Button("Choose \(title.lowercased())") { picking = true }
                .withMediaPicker(type: .library, isPresented: $picking, selectedImageURL: $selected)
                .onChange(of: selected) { _, value in if value != nil { removed = false } }
            if selected != nil || (!removed && current != nil) {
                Button("Remove \(title.lowercased())", role: .destructive) {
                    selected = nil
                    removed = true
                }
            }
        }
    }
}
