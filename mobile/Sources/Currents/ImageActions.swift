import SwiftUI
#if os(iOS)
import UIKit
import Photos
#endif

struct ImageActions: View {
    let save: Save
    let quickSave: Bool
    @Environment(Session.self) private var session
    @Environment(MobileNavigation.self) private var nav
    @Environment(\.dismiss) private var dismiss
    @State private var page = ""
    @State private var error: String?
    @State private var busy = false
    @State private var suggestion: CollectionItem?
    @State private var reason = ""
    @State private var reasonType = "sexual"

    private var link: URL {
        CurrentsAPI.address("/profile/\(save.author.handle)/save/" + String(save.uri.split(separator: "/").last ?? ""))
    }
    var body: some View {
        NavigationStack {
            if page == "Login" { SignInView() }
            else if page == "Save" {
                DestinationView(existing: (save.viewer?.saves ?? []).map { $0.collectionUri }) { item in
                    try await resave(item)
                }
            } else if page == "Report" {
                Form {
                    Picker("Reason", selection: $reasonType) {
                        Text("Sexual content").tag("sexual")
                        Text("Violent or graphic content").tag("violence")
                        Text("Flag as AI-generated").tag("ai-generated")
                        Text("Other").tag("other")
                    }
                    TextField("Explain why you are reporting this image", text: $reason)
                    Button("Submit report") { perform { try await report() } }
                    if let error { Text(error) }
                }.disabled(busy).navigationTitle("Report image")
            } else {
                ScrollView {
                    VStack(spacing: 12) {
                        Text(quickSave ? "Quick actions" : "Image actions").font(.headline)
                        Text("Save, share, hide, or report this image.").foregroundStyle(CurrentsStyle.subtle)
                        LazyVGrid(columns: [GridItem(.flexible()), GridItem(.flexible())], spacing: 8) {
                            action("Download", "arrow.down.to.line") { perform { try await media(copy: false) } }
                            action("Copy image", "doc.on.doc") { perform { try await media(copy: true) } }
                            ShareLink(item: link) { actionLabel("Share", "square.and.arrow.up") }
                            action("Copy link", "link") {
                                #if os(iOS)
                                UIPasteboard.general.string = link.absoluteString
                                #elseif SKIP
                                copyPublicLink(link.absoluteString)
                                #endif
                                dismiss()
                            }
                            action("Hide from feed", "eye.slash") {
                                guard session.viewer != nil else { page = "Login"; return }
                                perform {
                                    let body = try JSONEncoder().encode(["uri": save.uri])
                                    _ = try await session.api.request("/api/feed/hidden", method: "POST", body: body, type: "application/json")
                                    nav.hidden.insert(save.content.blobCid ?? save.uri)
                                    dismiss()
                                }
                            }
                            action("Report", "flag") { page = session.viewer == nil ? "Login" : "Report" }
                        }
                        if quickSave {
                            Divider()
                            Button {
                                if session.viewer == nil { page = "Login" }
                                else if let suggestion { perform { try await resave(suggestion) } }
                                else { page = "Save" }
                            } label: { SolidPill(title: suggestion.map { "Save to \($0.name)" } ?? "Quick Save") }
                            Button("Save somewhere else") { page = session.viewer == nil ? "Login" : "Save" }
                                .frame(minHeight: 48)
                        }
                        if busy { ProgressView() }
                        if let error { Text(error) }
                    }.padding().disabled(busy)
                }.presentationDetents([.medium, .large])
            }
        }.interactiveDismissDisabled(busy)
        .task {
            guard quickSave, let viewer = session.viewer else { return }
            let last = UserDefaults.standard.string(forKey: "lastCollection." + viewer.did)
            var target = last
            let prefData = try? await session.api.request("/api/preferences")
            let mode = prefData.flatMap { try? JSONDecoder().decode(SavePreference.self, from: $0) }?.saveSuggestionMode ?? "recommended-then-last-used"
            if mode == "recommended-then-last-used" && nav.mode == "Explore", let recent = nav.exploreDestination {
                target = recent
            } else if mode != "last-used" {
                let body = try? JSONEncoder().encode(["saveUris": [save.uri]])
                if let data = try? await session.api.request("/api/save-suggestions", method: "POST", body: body, type: "application/json"),
                   let result = try? JSONDecoder().decode(Suggestions.self, from: data) { target = result.suggestions[save.uri] ?? last }
            }
            let collections = try? await session.api.collections(viewer.did)
            suggestion = collections?.first { $0.uri == target && !(save.viewer?.saves ?? []).contains(where: { $0.collectionUri == target }) }
        }
    }

    private struct SavePreference: Decodable { let saveSuggestionMode: String }
    private struct Suggestions: Decodable { let suggestions: [String: String] }
    private struct Report: Encodable { let reasonType: String; let reason: String; let subject: [String: String] }

    private func report() async throws {
        let body = Report(reasonType: reasonType, reason: reason,
                          subject: ["$type": "com.atproto.repo.strongRef", "uri": save.uri, "cid": ""])
        _ = try await session.api.request("/xrpc/com.atproto.moderation.createReport", method: "POST",
                                          body: try JSONEncoder().encode(body), type: "application/json")
        dismiss()
    }

    private func resave(_ destination: CollectionItem?) async throws {
        try await session.api.resave(save.uri, destination: destination?.uri ?? "")
        nav.remember(destination?.uri, viewer: session.viewer)
        dismiss()
    }

    private func action(_ title: String, _ icon: String, _ tap: @escaping () -> Void) -> some View {
        Button(action: tap) { actionLabel(title, icon) }
    }

    private func actionLabel(_ title: String, _ icon: String) -> some View {
        VStack(spacing: 4) {
            Image(systemName: icon)
            Text(title).font(CurrentsStyle.font(14))
        }.frame(maxWidth: .infinity, minHeight: 56)
            .overlay { RoundedRectangle(cornerRadius: 8).stroke(CurrentsStyle.subtle.opacity(0.25)) }
    }

    private func perform(_ action: @escaping () async throws -> Void) {
        guard !busy else { return }
        busy = true
        Task {
            defer { busy = false }
            do { try await action() } catch { self.error = session.message(for: error) }
        }
    }

    private func media(copy: Bool) async throws {
        guard let raw = save.content.imageUrl, let url = URL(string: raw), url.scheme == "https" else {
            throw AppProblem(message: "This image is unavailable.")
        }
        let (data, response) = try await URLSession.shared.data(from: url)
        guard let http = response as? HTTPURLResponse, http.statusCode == 200,
              let mime = http.mimeType, mime.hasPrefix("image/") else { throw AppProblem(message: "Could not download the image.") }
        #if os(iOS)
        if copy {
            guard let image = UIImage(data: data) else { throw AppProblem(message: "Could not copy this image.") }
            UIPasteboard.general.image = image
        } else {
            try await PHPhotoLibrary.shared().performChanges {
                PHAssetCreationRequest.forAsset().addResource(with: .photo, data: data, options: nil)
            }
        }
        #elseif SKIP
        try exportPublicImage(data, mime, copy)
        #endif
        dismiss()
    }
}
