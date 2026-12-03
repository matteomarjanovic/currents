import Foundation
import Observation
import SwiftUI

// Android grants temporary read access to content URIs from the system Sharesheet.
@MainActor @Observable public final class IncomingShare {
    public static let shared = IncomingShare()
    var files: [URL] = []
    var page = ""
    var presented = false

    public func receive(_ sources: [String], page: String) {
        let urls = sources.compactMap { URL(string: $0) }.filter { $0.scheme == "content" }
        guard !urls.isEmpty || !page.isEmpty else { return }
        self.files = urls
        self.page = page
        presented = true
    }
}

struct SharedImagesView: View {
    @Environment(Session.self) private var session
    @Environment(\.dismiss) private var dismiss
    @State private var files: [URL]
    @State private var page: String
    @State private var choices: [String] = []
    @State private var selected: [String] = []
    @State private var items: [CollectionItem] = []
    @State private var destination = ""
    @State private var completed = 0
    @State private var busy = false
    @State private var finished = false
    @State private var problem: String?

    private var needsExtraction: Bool { files.isEmpty && choices.isEmpty }

    init(share: IncomingShare) {
        _files = State(initialValue: share.files)
        _page = State(initialValue: share.page)
    }

    var body: some View {
        Group {
            if session.viewer == nil { SignInView() }
            else {
                Form {
                    if finished {
                        Text("Saved \(completed) images")
                    } else {
                        if !files.isEmpty {
                            Text("\(files.count) shared images")
                        } else if choices.isEmpty {
                            TextField("Shared webpage URL", text: $page)
                        } else {
                            ForEach(choices, id: \.self) { source in
                                Button {
                                    if selected.contains(source) { selected.removeAll { $0 == source } }
                                    else { selected.append(source) }
                                } label: {
                                    HStack {
                                        AsyncImage(url: URL(string: source)) { image in
                                            image.resizable().scaledToFit()
                                        } placeholder: { ProgressView() }
                                        .frame(width: 64, height: 64)
                                        Text(URL(string: source)?.lastPathComponent ?? "Image").lineLimit(2)
                                        if selected.contains(source) { Image(systemName: "checkmark") }
                                    }
                                }.accessibilityValue(selected.contains(source) ? "Selected" : "Unselected")
                            }
                        }
                        Picker("Save to", selection: $destination) {
                            Text("Unsorted").tag("")
                            ForEach(items) { item in Text(destinationName(item, among: items)).tag(item.uri) }
                        }.disabled(completed > 0)
                        if completed > 0 { Text("\(completed) saved") }
                    }
                    if let problem { Text(problem) }
                }.disabled(busy)
            }
        }
        .navigationTitle("Save to Currents")
        .inlineTitle()
        .toolbar {
            if !finished {
                ToolbarItem(placement: .cancellationAction) { Button("Close") { dismiss() }.disabled(busy) }
            }
            if session.viewer != nil {
                ToolbarItem(placement: .confirmationAction) {
                    if finished {
                        Button("Done") { dismiss() }.sheetConfirmationStyle()
                    } else if needsExtraction {
                        Button(busy ? "Finding…" : "Find") { Task { await extract() } }
                            .sheetConfirmationStyle()
                            .disabled(busy || page.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                    } else {
                        Button(busy ? "Saving…" : "Save") { Task { await submit() } }
                            .sheetConfirmationStyle().disabled(busy || (files.isEmpty && selected.isEmpty))
                    }
                }
            }
        }
        .interactiveDismissDisabled(busy)
        .task(id: session.viewer?.did ?? "") {
            guard let viewer = session.viewer else { return }
            do { items = try await session.api.collections(viewer.did) }
            catch { problem = session.message(for: error) }
        }
    }

    private func extract() async {
        guard !busy else { return }
        guard let url = URL(string: page), ["http", "https"].contains(url.scheme ?? "") else {
            problem = "Enter a webpage address."
            return
        }
        busy = true
        defer { busy = false }
        do {
            let json = try JSONEncoder().encode(["url": page])
            let data = try await session.api.request("/api/extract-images", method: "POST", body: json, type: "application/json")
            let response = try JSONDecoder().decode(Extracted.self, from: data)
            choices = response.images.filter { URL(string: $0)?.scheme == "https" }
            problem = choices.isEmpty ? "No images found on this page." : nil
        } catch { problem = session.message(for: error) }
    }

    private struct Extracted: Decodable { let images: [String] }

    private func submit() async {
        guard !busy, !files.isEmpty || !selected.isEmpty else { return }
        busy = true
        problem = nil
        defer { busy = false }
        do {
            while let file = files.first {
                try await session.api.upload(file: file, remote: "", alt: "", note: "", destination: destination)
                files.removeFirst()
                completed += 1
            }
            while let source = selected.first {
                try await session.api.upload(file: nil, remote: source, alt: "", note: "", destination: destination, origin: page)
                selected.removeFirst()
                choices.removeAll { $0 == source }
                completed += 1
            }
            finished = true
        } catch { problem = session.message(for: error) }
    }
}
