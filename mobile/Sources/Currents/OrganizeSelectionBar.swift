import SwiftUI

struct OrganizeSelectionBar: View {
    let source: String?
    let saves: [Save]
    let loadedCount: Int
    @Binding var busy: Bool
    let selectAll: () -> Void
    let clear: () -> Void
    let finish: (Set<String>) -> Void
    let reload: () async -> Void

    @Environment(Session.self) private var session
    @Environment(MobileNavigation.self) private var nav
    @State private var panel = ""
    @State private var message: String?
    @State private var askRemoval = false
    @State private var destinations: [CollectionItem] = []
    @State private var destinationQuery = ""
    @State private var destinationPath: [String] = []
    @State private var destinationProblem: String?
    @State private var loadingDestinations = true
    @State private var labels: Set<String> = []
    @State private var credit = ""
    @State private var license = ""
    @State private var sourceURL = ""

    private var ownsCollection: Bool {
        guard let source, let viewer = session.viewer else { return false }
        return source.isEmpty || source.hasPrefix("at://\(viewer.did)/is.currents.feed.collection/")
    }

    private var hasAttribution: Bool {
        [credit, license, sourceURL].contains { !$0.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty }
    }

    var body: some View {
        HStack(spacing: 12) {
            Menu {
                Button { selectAll() } label: { Label("Select All Loaded", systemImage: "checkmark.circle") }
                    .disabled(saves.count == loadedCount)
                Button { clear() } label: { Label("Deselect All", systemImage: "circle") }
                    .disabled(saves.isEmpty)
                Divider()
                Group {
                    Button { panel = "Copy" } label: { Label("Copy to Collection", systemImage: "folder.badge.plus") }
                    if ownsCollection {
                        Button { panel = "Move" } label: { Label("Move to Collection", systemImage: "folder") }
                    }
                    Button { download() } label: { Label("Download", systemImage: "arrow.down.to.line") }
                    if ownsCollection {
                        Button { panel = "Attribution" } label: { Label("Attribution", systemImage: "quote.opening") }
                            .disabled(!saves.contains { $0.content.blobCid != nil })
                        Button { panel = "Labels" } label: { Label("Add Labels", systemImage: "tag") }
                    }
                }.disabled(saves.isEmpty)
            } label: {
                Image(systemName: "ellipsis.circle").font(.title2).frame(width: 44, height: 44)
            }.accessibilityLabel("Selection actions").disabled(busy)

            Spacer(minLength: 0)
            if busy { ProgressView("Updating…").font(.subheadline) }
            else {
                Text(saves.isEmpty ? "Select images" : "\(saves.count) selected")
                    .font(.subheadline.weight(.semibold))
                    .accessibilityIdentifier("organizeSelectionCount")
            }
            Spacer(minLength: 0)
            if ownsCollection {
                Button(role: .destructive) { Task { await prepareRemoval() } } label: {
                    Image(systemName: "trash").font(.title2).foregroundStyle(.red).frame(width: 44, height: 44)
                }.accessibilityLabel("Remove from collection").disabled(busy || saves.isEmpty)
            } else {
                Color.clear.frame(width: 44, height: 44).accessibilityHidden(true)
            }
        }
        .padding(.horizontal, 12).padding(.vertical, 4)
        .sheet(isPresented: Binding(get: { !panel.isEmpty }, set: { if !$0 { closePanel() } })) {
            NavigationStack(path: $destinationPath) {
                panelContent
                    .navigationTitle(panel == "Copy" || panel == "Move" ? panel + " to collection" : panel)
                    .inlineTitle()
                    .toolbar {
                        ToolbarItem(placement: .cancellationAction) {
                            Button("Cancel") { closePanel() }.disabled(busy)
                        }
                        if panel == "Attribution" {
                            ToolbarItem(placement: .confirmationAction) {
                                if hasAttribution {
                                    Button("Add") { applyAttribution() }.sheetConfirmationStyle().disabled(busy)
                                } else {
                                    Button("Clear", role: .destructive) { applyAttribution() }
                                        .tint(.red).disabled(busy)
                                }
                            }
                        } else if panel == "Labels" {
                            ToolbarItem(placement: .confirmationAction) {
                                Button("Add") { Task { await applyLabels() } }
                                    .sheetConfirmationStyle().disabled(busy || labels.isEmpty)
                            }
                        }
                    }
                    .navigationDestination(for: String.self) { uri in
                        if let parent = destinations.first(where: { $0.uri == uri }) {
                            destinationList(parent: parent).navigationTitle(parent.name).inlineTitle()
                        }
                    }
            }
            .interactiveDismissDisabled(busy)
            #if os(iOS) && !SKIP
            .presentationDetents([.medium, .large])
            .presentationContentInteraction(.resizes)
            .presentationDragIndicator(.visible)
            #endif
        }
        .alert("Remove from collection?", isPresented: $askRemoval) {
            Button("Keep in Profile") { remove(keepingLastCopy: true) }
            Button("Delete permanently", role: .destructive) { remove(keepingLastCopy: false) }
            Button("Cancel", role: .cancel) {}
        } message: {
            Text("Some selected images would have no saves left. You can keep those images in Profile (Unsorted).")
        }
        .alert("Selection actions", isPresented: Binding(get: { message != nil }, set: { if !$0 { message = nil } })) {
            Button("OK") { message = nil }
        } message: {
            Text(message ?? "")
        }
    }

    @ViewBuilder private var panelContent: some View {
        if panel == "Copy" || panel == "Move" {
            destinationList(parent: nil).task { await loadDestinations() }
        } else if panel == "Attribution" {
            Form {
                Text("Applies to each selected image in all your collections. Empty fields clear existing attribution.")
                    .foregroundStyle(.secondary)
                TextField("Credit", text: $credit)
                TextField("License", text: $license)
                TextField("Source URL", text: $sourceURL)
                    .autocorrectionDisabled()
            }.disabled(busy)
        } else if panel == "Labels" {
            Form {
                labelToggle("Porn", value: "porn")
                labelToggle("Sexual", value: "sexual")
                labelToggle("Nudity", value: "nudity")
                labelToggle("Graphic", value: "graphic-media")
                labelToggle("AI-generated", value: "currents-ai-generated")
            }.disabled(busy)
        }
    }

    private func destinationList(parent: CollectionItem?) -> some View {
        let last = session.viewer.flatMap { UserDefaults.standard.string(forKey: "lastCollection." + $0.did) }
        let items = orderedDestinations(destinations, parent: parent?.uri, last: last, suggestion: nil, matching: destinationQuery)
        return List {
            if loadingDestinations { ProgressView("Loading collections") }
            else if let destinationProblem {
                Text(destinationProblem)
                Button("Try again") { Task { await loadDestinations() } }
            } else {
                if !destinationQuery.isEmpty {
                    if items.isEmpty { Text("No matching collections.").foregroundStyle(.secondary) }
                } else if let parent {
                    if parent.uri != source { Button("Whole collection") { transfer(to: parent.uri) } }
                } else if source != "" {
                    Button { transfer(to: "") } label: { Label("Profile (Unsorted)", systemImage: "tray") }
                }
                ForEach(items) { item in
                    let hasSections = destinations.contains { $0.parentUri == item.uri }
                    if item.uri != source || hasSections {
                        if hasSections {
                            NavigationLink(value: item.uri) { destinationLabel(item) }
                        } else {
                            Button { transfer(to: item.uri) } label: { destinationLabel(item) }
                        }
                    }
                }
            }
        }.disabled(busy)
        .searchable(text: $destinationQuery, prompt: parent == nil ? "Filter collections" : "Filter sections")
        .onChange(of: destinationPath) { _, _ in destinationQuery = "" }
    }

    private func destinationLabel(_ item: CollectionItem) -> some View {
        HStack(spacing: 12) {
            CollectionThumbnail(item: item, prefs: session.prefs, size: 36)
            collectionMatch(destinationName(item, among: destinations), destinationQuery)
        }.frame(minHeight: 44)
    }

    private func labelToggle(_ title: String, value: String) -> some View {
        Toggle(title, isOn: Binding(get: { labels.contains(value) }, set: { enabled in
            if enabled { labels.insert(value) } else { labels.remove(value) }
        }))
    }

    private func closePanel() {
        panel = ""
        destinationPath = []
        destinationQuery = ""
        labels.removeAll()
        credit = ""
        license = ""
        sourceURL = ""
    }

    private func loadDestinations() async {
        guard let viewer = session.viewer else { return }
        loadingDestinations = true
        destinationProblem = nil
        defer { loadingDestinations = false }
        do {
            let indexed = try await session.api.collections(viewer.did)
            try Task.checkCancellation()
            destinations = nav.mergeNewCollections(with: indexed)
        } catch { if !Task.isCancelled { destinationProblem = session.message(for: error) } }
    }

    private func transfer(to destination: String) {
        guard let viewer = session.viewer, destination != source else { return }
        let move = panel == "Move"
        guard !move || ownsCollection else { return }
        closePanel()
        run { save in
            if !nav.destinations(for: save).contains(destination) {
                let membership = try await session.api.resave(save.uri, destination: destination)
                nav.didSave(save, membership: membership, viewer: viewer)
            }
            if move {
                try await session.api.removeSave(save.uri, viewerDID: viewer.did)
                nav.didRemove(saveURI: save.uri)
            }
        }
    }

    private struct Preferences: Decodable {
        let lastSaveRemovalAction: String?
    }

    private func prepareRemoval() async {
        guard ownsCollection, !busy, !saves.isEmpty else { return }
        let removing = Set(saves.map { $0.uri })
        if source != "" && saves.contains(where: { save in !nav.memberships(for: save).contains { !removing.contains($0.saveUri) } }) {
            busy = true
            do {
                let data = try await session.api.request("/api/preferences")
                let preference = try JSONDecoder().decode(Preferences.self, from: data)
                busy = false
                if preference.lastSaveRemovalAction == "move-to-profile" { remove(keepingLastCopy: true) }
                else if preference.lastSaveRemovalAction == "delete" { remove(keepingLastCopy: false) }
                else { askRemoval = true }
            } catch {
                busy = false
                message = session.message(for: error)
            }
        } else {
            remove(keepingLastCopy: false)
        }
    }

    private func remove(keepingLastCopy: Bool) {
        guard ownsCollection, let viewer = session.viewer else { return }
        run { save in
            if keepingLastCopy && !nav.memberships(for: save).contains(where: { $0.saveUri != save.uri }) {
                let membership = try await session.api.resave(save.uri, destination: "")
                nav.didSave(save, membership: membership, viewer: viewer)
            }
            try await session.api.removeSave(save.uri, viewerDID: viewer.did)
            nav.didRemove(saveURI: save.uri)
        }
    }

    private func download() {
        run { save in
            try await ImageActionCommands(save: save, session: session, nav: nav).perform(.download)
        }
    }

    private func applyAttribution() {
        guard ownsCollection else { return }
        let text = credit.trimmingCharacters(in: .whitespacesAndNewlines)
        let terms = license.trimmingCharacters(in: .whitespacesAndNewlines)
        let url = sourceURL.trimmingCharacters(in: .whitespacesAndNewlines)
        closePanel()
        var updated: Set<String> = []
        run(refresh: true) { save in
            guard let cid = save.content.blobCid, !cid.isEmpty else {
                throw AppProblem(message: "This image has no attribution record.")
            }
            if !updated.contains(cid) {
                try await session.api.updateAttribution(blobCID: cid, credit: text, license: terms, url: url)
                updated.insert(cid)
            }
        }
    }

    private func applyLabels() async {
        guard ownsCollection, let viewer = session.viewer, !busy, !labels.isEmpty else { return }
        let selectedLabels = Array(labels).sorted()
        let targets = saves
        closePanel()
        busy = true
        defer { busy = false }
        var completed: Set<String> = []
        var skipped = 0
        var failed = 0
        do {
            var start = 0
            while start < targets.count {
                let end = min(start + 500, targets.count)
                let batch = Array(targets[start..<end])
                let result = try await session.api.addLabels(selectedLabels, to: batch, viewerDID: viewer.did)
                skipped += result.skipped
                failed += result.failed
                if result.failed == 0 { completed.formUnion(batch.map { $0.uri }) }
                start = end
            }
            await reload()
            if failed > 0 || skipped > 0 {
                message = "\(failed) failed · \(skipped) skipped."
                if failed == 0 { return }
            }
            finish(completed)
        } catch {
            if !completed.isEmpty { await reload() }
            message = session.message(for: error)
            finish(completed)
        }
    }

    private func run(refresh: Bool = false, action: @escaping (Save) async throws -> Void) {
        guard !busy, !saves.isEmpty else { return }
        let targets = saves
        busy = true
        Task {
            defer { busy = false }
            var completed: Set<String> = []
            var failure: String?
            for save in targets {
                do {
                    try await action(save)
                    completed.insert(save.uri)
                } catch {
                    failure = session.message(for: error)
                    if session.viewer == nil { break }
                }
            }
            if refresh && !completed.isEmpty { await reload() }
            if let failure {
                message = "\(completed.count) of \(targets.count) completed. \(failure)"
            }
            finish(completed)
        }
    }
}
