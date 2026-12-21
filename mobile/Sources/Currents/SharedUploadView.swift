#if os(iOS) && !SKIP
import SwiftUI
import UniformTypeIdentifiers

// The host has already chosen the source. Keep a single root so Back never
// takes the user to the app's unrelated source picker.
struct SharedUploadView: View {
    let api: CurrentsAPI?
    let providers: [NSItemProvider]
    let directory: URL
    let close: () -> Void

    private struct Input {
        let viewer: Actor
        let collections: [CollectionItem]
        let prefs: Moderation
        let upload: SharedUpload
    }

    @State private var input: Input?
    @State private var problem: String?
    @State private var completed = 0

    var body: some View {
        Group {
            if completed > 0 {
                VStack(spacing: 12) {
                    Image(systemName: "checkmark.circle.fill").font(.largeTitle).foregroundStyle(.green)
                    Text(completed == 1 ? "Image saved" : "\(completed) images saved")
                }
                .task {
                    try? await Task.sleep(for: .seconds(1))
                    if !Task.isCancelled { close() }
                }
            } else if let input, let api {
                ImageUploadFlow(items: input.collections, viewer: input.viewer, api: api,
                    prefs: input.prefs, message: errorMessage, shared: input.upload,
                    completed: { completed = $0 })
            } else {
                NavigationStack {
                    VStack(spacing: 16) {
                        if let problem {
                            Text(problem).multilineTextAlignment(.center)
                            if api != nil {
                                Button("Try again") { Task { await load() } }
                            }
                        } else { ProgressView("Preparing images…") }
                    }
                    .padding()
                    .navigationTitle("Save to Currents").inlineTitle()
                    .toolbar {
                        ToolbarItem(placement: .cancellationAction) { Button("Cancel", action: close) }
                    }
                }
                .task { await load() }
            }
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .background(CurrentsStyle.wash.ignoresSafeArea())
        .tint(.primary)
    }

    private func errorMessage(_ error: Error) -> String {
        if case APIError.unauthorized = error { return "Open Currents and sign in again to save." }
        if case APIError.scopeMissing = error { return "Open Currents and sign in again to grant permission to save." }
        return error.localizedDescription
    }

    private func load() async {
        guard let api else { problem = "Sign in to Currents first, then share again."; return }
        problem = nil
        do {
            let viewer = try await api.me()
            let items = try await api.collections(viewer.did)
            let prefs = (try? await api.moderation()) ?? .guest
            let upload = try await prepare(api)
            try Task.checkCancellation()
            input = Input(viewer: viewer, collections: items, prefs: prefs, upload: upload)
        } catch {
            try? FileManager.default.removeItem(at: directory)
            if !Task.isCancelled { problem = errorMessage(error) }
        }
    }

    private func prepare(_ api: CurrentsAPI) async throws -> SharedUpload {
        let images = providers.filter { $0.hasItemConformingToTypeIdentifier(UTType.image.identifier) }
        if !images.isEmpty {
            var files: [URL] = []
            for provider in images {
                try Task.checkCancellation()
                let data = try await imageData(provider)
                files.append(try await ImageUploadFlow.stage(data, in: directory))
            }
            return SharedUpload(urls: files, origin: "", close: close)
        }
        for provider in providers {
            let url: URL?
            if provider.hasItemConformingToTypeIdentifier(UTType.url.identifier) {
                url = try await withCheckedThrowingContinuation { continuation in
                    _ = provider.loadTransferable(type: URL.self) { continuation.resume(with: $0) }
                }
            } else if provider.hasItemConformingToTypeIdentifier(UTType.text.identifier) {
                let text: String = try await withCheckedThrowingContinuation { continuation in
                    _ = provider.loadTransferable(type: String.self) { continuation.resume(with: $0) }
                }
                url = text.range(of: #"https?://\S+"#, options: .regularExpression).flatMap { URL(string: String(text[$0])) }
            } else { continue }
            if let url, let scheme = url.scheme?.lowercased(), ["http", "https"].contains(scheme), url.host != nil {
                let link = url.absoluteString
                let urls = try await api.uploadImages(from: link)
                return SharedUpload(urls: urls, origin: link, close: close)
            }
        }
        throw AppProblem(message: "Share an image or a link to a webpage.")
    }

    private func imageData(_ provider: NSItemProvider) async throws -> Data {
        let item = try await provider.loadItem(forTypeIdentifier: UTType.image.identifier, options: nil)
        if let file = item as? URL, file.isFileURL {
            return try Data(contentsOf: file, options: .mappedIfSafe)
        }
        if let data = item as? Data { return data }
        if let image = item as? UIImage, let data = image.pngData() { return data }
        throw AppProblem(message: "One of the shared photos couldn’t be opened.")
    }
}

#if DEBUG && targetEnvironment(simulator) && !SHARE_EXTENSION
struct ShareFixtureView: View {
    @State private var closed = false
    @State private var folder = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
    @State private var providers: [NSItemProvider] = {
        if ProcessInfo.processInfo.arguments.contains("--test-share-photos") {
            return [UIColor.systemTeal, .systemOrange].map { color in
                let image = UIGraphicsImageRenderer(size: CGSize(width: 120, height: 160)).image { context in
                    color.setFill()
                    context.fill(CGRect(x: 0, y: 0, width: 120, height: 160))
                }
                return NSItemProvider(object: image)
            }
        }
        if ProcessInfo.processInfo.arguments.contains("--test-share-text") {
            return [NSItemProvider(object: "Look at https://example.com/single" as NSString)]
        }
        return [NSItemProvider(object: URL(string: "https://example.com/gallery")! as NSURL)]
    }()

    var body: some View {
        if closed { Text("Share closed") }
        else {
            SharedUploadView(api: CurrentsAPI(token: nil), providers: providers, directory: folder) {
                try? FileManager.default.removeItem(at: folder)
                closed = true
            }
        }
    }
}
#endif
#endif
