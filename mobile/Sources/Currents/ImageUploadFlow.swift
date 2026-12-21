#if os(iOS) && !SKIP
import SwiftUI
#if !SHARE_EXTENSION
import PhotosUI
#endif
import ImageIO

private struct UploadDraft {
    let url: URL
    var selected = true
    var alt = ""
    var note = ""
    var labels: Set<String> = []
    var saved = false
}

private enum UploadPage: Hashable {
    #if !SHARE_EXTENSION
    case web
    #endif
    case selection, details, labels, destination, sections(String)
}

extension CurrentsAPI {
    func uploadImages(from page: String) async throws -> [URL] {
        let body = try JSONEncoder().encode(["url": page])
        let data = try await request("/api/extract-images", method: "POST", body: body, type: "application/json")
        try Task.checkCancellation()
        let results = try JSONDecoder().decode([String: [String]].self, from: data)["images"] ?? []
        var seen = Set<URL>()
        let urls = results.compactMap { URL(string: $0) }.filter {
            $0.scheme?.lowercased() == "https" && $0.host != nil && seen.insert($0).inserted
        }
        guard !urls.isEmpty else { throw AppProblem(message: "No HTTPS images were found on this page.") }
        return urls
    }
}

struct SharedUpload {
    let urls: [URL]
    let origin: String
    let close: () -> Void
}

struct ImageUploadFlow: View {
    let items: [CollectionItem]
    let viewer: Actor
    let api: CurrentsAPI
    let prefs: Moderation
    let message: (Error) -> String
    var shared: SharedUpload? = nil
    var created: (CollectionItem) -> Void = { _ in }
    let completed: (Int) -> Void
    var changed: () -> Void = {}
    @State private var added: [CollectionItem] = []
    @Environment(\.dismiss) private var dismiss
    @GestureState private var held: UploadPeek?
    @State private var inspected: URL?
    @State private var path: [UploadPage] = []
    @Environment(\.dynamicTypeSize) private var typeSize
    @State private var drafts: [UploadDraft] = []
    @State private var directory = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
    #if !SHARE_EXTENSION
    @State private var photos: [PhotosPickerItem] = []
    #endif
    @State private var address = ""
    @State private var origin = ""
    @State private var current = 0
    @State private var activeLabel = "nudity"
    @State private var destination: String?
    @State private var creating = false
    @State private var query = ""
    @State private var preparing: Task<Void, Never>?
    @State private var uploading = false
    private var busy: Bool { uploading || preparing != nil }
    private var hasEdits: Bool {
        drafts.contains { !$0.saved && (!$0.alt.isEmpty || !$0.note.isEmpty || !$0.labels.isEmpty) }
    }
    @State private var problem: String?
    @State private var confirmDiscard = false

    private let labels = [("nudity","Nudity"),("sexual","Sexual"),("porn","Porn"),
                          ("graphic-media","Graphic"),("currents-ai-generated","AI-generated")]
    private var selected: [Int] { drafts.indices.filter { drafts[$0].selected } }
    private var saved: Int { drafts.filter(\.saved).count }
    private var collections: [CollectionItem] { items + added }
    private var compact: Bool { shared == nil && path.isEmpty && !typeSize.isAccessibilitySize }

    private func close() {
        if let shared { shared.close() } else { dismiss() }
    }

    @ViewBuilder private var firstPage: some View {
        if shared != nil {
            Group {
                if drafts.isEmpty { ProgressView("Preparing images…") }
                else if !origin.isEmpty && drafts.count > 1 { selection }
                else { details }
            }
            .toolbar { cancel }
        } else {
            #if !SHARE_EXTENSION
            source
            #endif
        }
    }

    private var creatingIn: CollectionItem? {
        guard case .sections(let uri) = path.last else { return nil }
        return collections.first { $0.uri == uri }
    }

    var body: some View {
        NavigationStack(path: $path) {
            firstPage
                .navigationDestination(for: UploadPage.self) { page in
                    Group {
                        switch page {
                        #if !SHARE_EXTENSION
                        case .web: webSource
                        #endif
                        case .selection: selection
                        case .details: details
                        case .labels: labelGrid
                        case .destination: destinations(nil)
                        case .sections(let uri): destinations(uri)
                        }
                    }
                }
        }
        .presentationDetents(compact ? [.height(drafts.isEmpty ? 248 : 330)] : [.large])
        .presentationDragIndicator(.visible)
        .disabled(busy)
        .accessibilityHidden(inspected != nil)
        .overlay {
            if busy {
                VStack(spacing: 12) {
                    if uploading {
                        ProgressView(value: Double(saved), total: Double(selected.count))
                        Text("Saved \(saved) of \(selected.count)")
                    } else { ProgressView("Preparing images…") }
                }
                .padding(24).frame(maxWidth: 260)
                .background(.regularMaterial, in: RoundedRectangle(cornerRadius: 22))
            }
            UploadPreview(held: held, inspected: $inspected)
        }
        .background {
            UploadSheetPresentation(expanded: !compact,
                                    edited: hasEdits, uploading: uploading) { confirmDiscard = true }
        }
        .interactiveDismissDisabled(uploading)
        .alert("Couldn’t finish", isPresented: Binding(get: { problem != nil }, set: { if !$0 { problem = nil } })) {
            Button("OK") {}
        } message: { Text(problem ?? "") }
        .alert("Discard your edits?", isPresented: $confirmDiscard) {
            Button("Discard", role: .destructive) { close() }
            Button("Keep editing", role: .cancel) {}
        }
        .sheet(isPresented: $creating) {
            NavigationStack {
                NewCollectionView(api: api, message: message, fixedParent: creatingIn) { item in
                    added.append(item)
                    created(item)
                    destination = item.uri
                    query = ""
                    creating = false
                }
            }.presentationDetents([.medium, .large])
        }
        .onAppear {
            if let shared, drafts.isEmpty { start(shared.urls, page: shared.origin) }
        }
        .onDisappear {
            preparing?.cancel()
            try? FileManager.default.removeItem(at: directory)
            if saved > 0 { changed() }
        }
    }

    @ToolbarContentBuilder private var cancel: some ToolbarContent {
        ToolbarItem(placement: .cancellationAction) {
            Button("Cancel") {
                if hasEdits { confirmDiscard = true } else { close() }
            }.disabled(busy)
        }
    }

    #if !SHARE_EXTENSION
    private var source: some View {
        ScrollView {
            VStack(spacing: 16) {
                HStack(spacing: 12) {
                    PhotosPicker(selection: $photos, selectionBehavior: .ordered, matching: .images) {
                        sourceCard("Photo Library", icon: "photo.on.rectangle.angled")
                    }
                    Button { path.append(.web) } label: {
                        sourceCard("Web URL", icon: "globe")
                    }
                }
                .buttonStyle(.plain)
                if !drafts.isEmpty {
                    Button("Resume upload (\(drafts.count))") { openDrafts() }
                    Text("Choosing a new source replaces the current selection and details.")
                        .font(.footnote).foregroundStyle(.secondary)
                }
            }.padding(20)
        }
        .scrollBounceBehavior(.basedOnSize)
        .navigationTitle("Upload images").inlineTitle()
        .toolbar { cancel }
        .onChange(of: photos) { _, chosen in
            guard !chosen.isEmpty else { return }
            photos = []
            prepare(chosen)
        }
    }

    private func sourceCard(_ title: LocalizedStringKey, icon: String) -> some View {
        VStack(spacing: 14) {
            Image(systemName: icon).font(.system(size: 44, weight: .medium))
                .frame(height: 52).accessibilityHidden(true)
            Text(title).font(.headline).multilineTextAlignment(.center)
        }
        .foregroundStyle(CurrentsStyle.ink)
        .padding(.horizontal, 6)
        .frame(maxWidth: .infinity, minHeight: 148)
        .background(CurrentsStyle.ink.opacity(0.075), in: RoundedRectangle(cornerRadius: 24))
        .contentShape(RoundedRectangle(cornerRadius: 24))
    }

    private var webSource: some View {
        Form {
            Section {
                TextField("Website or image URL", text: $address)
                    .keyboardType(.URL).textInputAutocapitalization(.never).autocorrectionDisabled()
                    .submitLabel(.go).onSubmit { findImages() }
            } footer: {
                Text("Paste a link to a page or an individual image.")
            }
        }
        .navigationTitle("Web URL").inlineTitle()
        .toolbar {
            ToolbarItem(placement: .confirmationAction) {
                Button("Find images") { findImages() }.sheetConfirmationStyle()
                    .disabled(busy || address.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
            }
        }
    }

    private func prepare(_ chosen: [PhotosPickerItem]) {
        guard !chosen.isEmpty, !busy else { return }
        preparing = Task {
            defer { preparing = nil }
            var urls: [URL] = []
            do {
                for item in chosen {
                    guard let data = try await item.loadTransferable(type: Data.self) else {
                        throw AppProblem(message: "Couldn’t read this photo.")
                    }
                    try Task.checkCancellation()
                    urls.append(try await Self.stage(data, in: directory))
                    try Task.checkCancellation()
                }
                start(urls, page: "")
            } catch {
                if Task.isCancelled {
                    try? FileManager.default.removeItem(at: directory)
                    return
                }
                for url in urls { try? FileManager.default.removeItem(at: url) }
                problem = (error as? AppProblem)?.message ?? error.localizedDescription
            }
        }
    }

    #endif

    nonisolated static func stage(_ data: Data, in folder: URL) async throws -> URL {
        guard data.count <= 20_000_000 else { throw AppProblem(message: "Choose images smaller than 20 MB.") }
        guard let source = CGImageSourceCreateWithData(data as CFData, nil), CGImageSourceGetCount(source) > 0
        else { throw AppProblem(message: "One of these files isn’t a readable image.") }
        try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
        let file = folder.appendingPathComponent(UUID().uuidString)
        try data.write(to: file, options: [.atomic, .completeFileProtection])
        return file
    }

    #if !SHARE_EXTENSION
    private func findImages() {
        guard !busy else { return }
        let page = address.trimmingCharacters(in: .whitespacesAndNewlines)
        guard let url = URL(string: page), url.scheme?.lowercased() == "https", url.host != nil else {
            problem = "Enter a website or image URL starting with https://."
            return
        }
        preparing = Task {
            defer { preparing = nil }
            do {
                let urls = try await api.uploadImages(from: page)
                try Task.checkCancellation()
                start(urls, page: page)
            } catch { if !Task.isCancelled { problem = message(error) } }
        }
    }

    #endif

    private func start(_ urls: [URL], page: String) {
        let local = page.isEmpty
        for old in drafts where old.url.isFileURL { try? FileManager.default.removeItem(at: old.url) }
        origin = page
        query = ""
        drafts = urls.map { UploadDraft(url: $0, selected: local || urls.count == 1) }
        current = 0
        destination = nil
        #if !SHARE_EXTENSION
        if shared == nil { openDrafts() }
        #endif
    }

    #if !SHARE_EXTENSION
    private func openDrafts() {
        if origin.isEmpty {
            path = [.details]
        } else {
            path = [.web, drafts.count > 1 ? .selection : .details]
        }
    }

    #endif

    private var selection: some View {
        ScrollView {
            VStack(spacing: 14) {
                HStack {
                    Text("\(selected.count) selected").font(.headline)
                    Spacer()
                    Button(selected.count == drafts.count ? "Deselect all" : "Select all") {
                        let value = selected.count != drafts.count
                        for i in drafts.indices { drafts[i].selected = value }
                    }
                }
                Text("Touch and hold an image to preview it.").font(.subheadline).foregroundStyle(.secondary)
                grid(Array(drafts.indices), label: nil)
            }.padding(16)
        }
        .navigationTitle("Select images").inlineTitle()
        .toolbar {
            ToolbarItem(placement: .confirmationAction) {
                Button("Next") {
                    guard let first = selected.first else { return }
                    current = first
                    path.append(.details)
                }.sheetConfirmationStyle().disabled(selected.isEmpty)
            }
        }
    }

    private func grid(_ indices: [Int], label: String?) -> some View {
        LazyVGrid(columns: [GridItem(.adaptive(minimum: 104), spacing: 6)], spacing: 6) {
            ForEach(indices, id: \.self) { i in
                let checked = label.map { drafts[i].labels.contains($0) } ?? drafts[i].selected
                UploadThumbnail(source: drafts[i].url, name: "Image \(i + 1)", selected: checked, held: $held, inspected: $inspected) {
                    if let label { setLabel(label, on: i, enabled: !checked) }
                    else { drafts[i].selected.toggle() }
                }
                .accessibilityIdentifier("uploadImage-\(i)")
            }
        }
    }

    private func thumbnails(editing: Bool) -> some View {
        ScrollView(.horizontal, showsIndicators: false) {
            LazyHStack(spacing: 8) {
                ForEach(selected, id: \.self) { i in
                    UploadThumbnail(source: drafts[i].url, name: "Image \(i + 1)", selected: editing && current == i, held: $held, inspected: $inspected) {
                        if editing { current = i }
                        else { inspected = drafts[i].url }
                    }.frame(width: 68, height: 68)
                }
            }
        }.frame(height: 68)
    }

    private var details: some View {
        Form {
            Section {
                VStack(spacing: 12) {
                    if selected.count > 1 { thumbnails(editing: true) }
                    Button {
                        inspected = drafts[current].url
                    } label: {
                        UploadArtwork(source: drafts[current].url, large: true, cornerRadius: 16)
                            .frame(height: selected.count == 1 ? 210 : 160)
                    }
                    .buttonStyle(.plain)
                    .accessibilityLabel("Preview image")
                }
                .listRowInsets(EdgeInsets())
                .listRowBackground(Color.clear)
            }
            Section {
                VStack(alignment: .leading, spacing: 5) {
                    Text("Alt text").font(.subheadline.weight(.semibold))
                    TextField("Describe what’s in this image", text: $drafts[current].alt, axis: .vertical)
                        .lineLimit(1...6)
                        .accessibilityIdentifier("uploadAlt")
                }
                VStack(alignment: .leading, spacing: 5) {
                    Text("Note").font(.subheadline.weight(.semibold))
                    TextField("Add a note", text: $drafts[current].note, axis: .vertical)
                        .lineLimit(1...5)
                }
            }
            if selected.count == 1 {
                Section {
                    DisclosureGroup("Content labels") {
                        ForEach(labels, id: \.0) { label in
                            Toggle(label.1, isOn: Binding(get: { drafts[current].labels.contains(label.0) },
                                set: { setLabel(label.0, on: current, enabled: $0) }))
                        }
                    }
                }
            }
        }
        .listSectionSpacing(16)
        .contentMargins(.top, 12, for: .scrollContent)
        .scrollDismissesKeyboard(.interactively)
        .navigationTitle("Image details").inlineTitle()
        .toolbar {
            ToolbarItem(placement: .confirmationAction) {
                Button("Next") { path.append(selected.count == 1 ? .destination : .labels) }.sheetConfirmationStyle()
            }
        }
    }

    private func setLabel(_ key: String, on index: Int, enabled: Bool) {
        if enabled { drafts[index].labels.insert(key) }
        else { drafts[index].labels.remove(key) }
    }

    private var labelGrid: some View {
        let all = selected.allSatisfy { drafts[$0].labels.contains(activeLabel) }
        return ScrollView {
            VStack(alignment: .leading, spacing: 14) {
                Text("Choose a label, then tap the images it applies to. Labels also apply to identical copies.")
                    .foregroundStyle(.secondary)
                HStack {
                    Picker("Label", selection: $activeLabel) {
                        ForEach(labels, id: \.0) { Text($0.1).tag($0.0) }
                    }.pickerStyle(.menu)
                    Spacer()
                    Button(all ? "Clear all" : "Apply to all") {
                        for i in selected { setLabel(activeLabel, on: i, enabled: !all) }
                    }
                }
                grid(selected, label: activeLabel)
            }.padding(16)
        }
        .navigationTitle("Content labels").inlineTitle()
        .toolbar {
            ToolbarItem(placement: .confirmationAction) {
                Button("Next") { path.append(.destination) }.sheetConfirmationStyle()
            }
        }
    }

    private func destinations(_ parent: String?) -> some View {
        let options = collections
        let last = UserDefaults.standard.string(forKey: "lastCollection." + viewer.did)
        let ordered = orderedDestinations(options, parent: parent, last: last, suggestion: nil)
        let term = query.trimmingCharacters(in: .whitespacesAndNewlines)
        let results = term.isEmpty ? ordered : options.filter {
            (parent == nil || $0.parentUri == parent) && $0.name.localizedCaseInsensitiveContains(term)
        }
        let counts = Dictionary(grouping: options, by: { $0.parentUri ?? "" }).mapValues(\.count)
        return ScrollView {
            LazyVStack(alignment: .leading, spacing: 8) {
                thumbnails(editing: false)
                if saved > 0 {
                    Text("\(saved) of \(selected.count) saved. Retry to save the remaining images.")
                }
                Button {
                    creating = true
                } label: {
                    Label(parent == nil ? "Create collection" : "Create section", systemImage: "plus")
                        .frame(minHeight: 44)
                }.disabled(saved > 0)
                if term.isEmpty {
                    if let parent, let root = options.first(where: { $0.uri == parent }) {
                        row(root, title: "Whole collection", count: 0)
                    } else if parent == nil {
                        SaveDestinationRow(title: "Profile", subtitle: "Public · Unsorted", item: nil,
                            avatar: viewer, saved: destination == "", opensSections: false, prefs: prefs,
                            actionHint: "Choose unsorted") { destination = "" }
                            .accessibilityIdentifier("uploadUnsorted")
                            .accessibilityValue(destination == "" ? "Unsorted, selected" : "Unsorted")
                            .disabled(saved > 0)
                    }
                }
                ForEach(results) { item in
                    row(item, title: parent == nil ? destinationName(item, among: options) : item.name,
                        count: max(counts[item.uri] ?? 0, item.sectionCount ?? 0))
                }
            }.padding(.horizontal, 16)
        }
        .searchable(text: $query, prompt: parent == nil ? "Filter collections" : "Filter sections")
        .navigationTitle(parent == nil ? "Save in…" : options.first(where: { $0.uri == parent })?.name ?? "Sections")
        .inlineTitle()
        .navigationBarBackButtonHidden(saved > 0 || busy)
        .safeAreaInset(edge: .bottom) {
            if let destination {
                let name = options.first(where: { $0.uri == destination }).map { destinationName($0, among: options) } ?? "Unsorted"
                Text("\(selected.count - saved) → \(name)").font(.subheadline.weight(.medium))
                    .padding(12).frame(maxWidth: .infinity).background(.regularMaterial)
            }
        }
        .toolbar {
            if saved > 0 { cancel }
            ToolbarItem(placement: .confirmationAction) {
                Button(saved == 0 ? "Save" : "Retry") { submit() }
                    .sheetConfirmationStyle().disabled(destination == nil || busy)
            }
        }
    }

    private func row(_ item: CollectionItem, title: String, count: Int) -> some View {
        let subtitle = count == 0 ? "Public" : count == 1 ? "Public · 1 section" : "Public · \(count) sections"
        return SaveDestinationRow(title: title, subtitle: subtitle, item: item, avatar: nil,
            saved: destination == item.uri, opensSections: count > 0, prefs: prefs,
            actionHint: "Choose this destination") {
                if count > 0 {
                    query = ""
                    path.append(.sections(item.uri))
                } else { destination = item.uri }
            }
            .accessibilityValue(destination == item.uri ? subtitle + ", selected" : subtitle)
            .disabled(saved > 0)
    }

    private func submit() {
        guard let destination, !busy else { return }
        uploading = true
        Task {
            defer { uploading = false }
            do {
                for index in selected where !drafts[index].saved {
                    let draft = drafts[index]
                    try await api.upload(file: draft.url.isFileURL ? draft.url : nil,
                        remote: draft.url.isFileURL ? "" : draft.url.absoluteString,
                        alt: draft.alt, note: draft.note, destination: destination, origin: origin,
                        labels: draft.labels.sorted())
                    drafts[index].saved = true
                }
                UserDefaults.standard.set(destination, forKey: "lastCollection." + viewer.did)
                completed(saved)
                if shared == nil { dismiss() }
            } catch { problem = message(error) }
        }
    }
}

// SwiftUI on iOS can prevent dismissal but doesn't expose the attempted swipe.
// Keep the sheet's own delegate for detents, dismissal and navigation callbacks.
private struct UploadSheetPresentation: UIViewControllerRepresentable {
    let expanded: Bool
    let edited: Bool
    let uploading: Bool
    let attempted: () -> Void

    func makeUIViewController(context: Context) -> Observer { Observer() }

    func updateUIViewController(_ observer: Observer, context: Context) {
        observer.expanded = expanded
        observer.blocked = uploading || edited
        observer.attempted = uploading ? nil : attempted
        observer.install()
    }

    static func dismantleUIViewController(_ observer: Observer, coordinator: ()) {
        if observer.sheet?.delegate === observer { observer.sheet?.delegate = observer.previous }
    }

    final class Observer: UIViewController, UISheetPresentationControllerDelegate {
        var expanded = false
        var blocked = false
        var attempted: (() -> Void)?
        weak var sheet: UIPresentationController?
        weak var previous: UIAdaptivePresentationControllerDelegate?

        override func viewDidLayoutSubviews() {
            super.viewDidLayoutSubviews()
            install()
        }

        func install() {
            var host = parent
            while let next = host?.parent { host = next }
            guard let presentation = host?.presentationController else { return }
            if presentation.delegate !== self {
                sheet = presentation
                previous = presentation.delegate
                presentation.delegate = self
            }
            // Keyboard dismissal can restore the compact picker height during a push.
            if expanded, let controller = host?.sheetPresentationController,
               controller.detents.map(\.identifier) != [.large] {
                controller.animateChanges {
                    controller.detents = [.large()]
                    controller.selectedDetentIdentifier = .large
                }
            }
        }

        func presentationControllerShouldDismiss(_ presentationController: UIPresentationController) -> Bool { !blocked }
        func presentationControllerDidAttemptToDismiss(_ presentationController: UIPresentationController) {
            if blocked { attempted?() }
        }

        override func responds(to selector: Selector!) -> Bool {
            super.responds(to: selector) || previous?.responds(to: selector) == true
        }

        override func forwardingTarget(for selector: Selector!) -> Any? {
            previous?.responds(to: selector) == true ? previous : super.forwardingTarget(for: selector)
        }
    }
}
#endif
