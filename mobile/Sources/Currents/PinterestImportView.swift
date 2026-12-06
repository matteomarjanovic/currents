import SwiftUI

struct PinterestImportView: View {
    let viewerDID: String
    @Environment(Session.self) private var session
    @Environment(MobileNavigation.self) private var nav
    @Environment(\.dismiss) private var dismiss
    @State private var input = ""
    @State private var profile: PinterestBoards?
    @State private var selected: Set<String> = []
    @State private var history: [PinterestImportSession] = []
    @State private var current: PinterestImportSession?
    @State private var jobs: [PinterestImportJob]?
    @State private var viewingHistory = false
    @State private var historyLoading = true
    @State private var historyProblem: String?
    @State private var busy = false
    @State private var problem: String?
    @State private var statusProblem: String?
    @State private var notice: String?
    @State private var statusRevision = 0
    @State private var reconnecting = false
    @State private var retryUnavailable = false
    @State private var pending: [PinterestImportTarget] = []
    @State private var destinations: [String: String] = [:]
    @State private var queuedCount = 0
    @State private var queueAttempted = false

    private var trimmedInput: String { input.trimmingCharacters(in: .whitespacesAndNewlines) }
    private var pollID: String { busy ? "" : (current?.id ?? "") + ":\(statusRevision)" }

    var body: some View {
        Group {
            if let current { progress(current) }
            else {
                Form {
                    if let problem { Text(problem) }
                    if let profile { boardPicker(profile.boards ?? []) }
                    else { entry }
                }
            }
        }
        .disabled(busy)
        .navigationTitle("Import from Pinterest").inlineTitle()
        .toolbar {
            ToolbarItem(placement: .cancellationAction) { Button("Close") { dismiss() }.disabled(busy) }
            if current == nil {
                ToolbarItem(placement: .confirmationAction) {
                    if profile == nil {
                        Button(busy ? "Loading…" : "Load boards") { Task { await loadBoards() } }
                            .sheetConfirmationStyle().disabled(busy || trimmedInput.isEmpty)
                    } else {
                        Button(busy ? "Preparing…" : "Import") { Task { await submit() } }
                            .sheetConfirmationStyle().disabled(busy || selected.isEmpty)
                    }
                }
            }
        }
        .interactiveDismissDisabled(busy)
        .navigationDestination(isPresented: $viewingHistory) { importHistory }
        .navigationDestination(isPresented: $reconnecting) {
            SignInView(onSignedIn: {
                reconnecting = false
                statusRevision += 1
            }).navigationTitle("Reconnect account").inlineTitle()
        }
        .task(id: pollID) { if let current, !busy { await poll(current.id) } }
    }

    private var entry: some View {
        Group {
            Section {
                TextField("Pinterest username or link", text: $input)
                    .autocorrectionDisabled().textInputAutocapitalization(.never)
                    .onSubmit { Task { await loadBoards() } }
            } footer: {
                Text("Use a public Pinterest profile or board link. Imported collections will be public.")
            }
            historyButton
        }
    }

    private var historyButton: some View {
        Button {
            historyLoading = true
            viewingHistory = true
        } label: {
            HStack {
                Text("View import history")
                Spacer(minLength: 12)
                Image(systemName: "chevron.right")
                    .font(.footnote.weight(.semibold))
                    .foregroundStyle(.secondary)
                    .accessibilityHidden(true)
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            #if !SKIP
            .contentShape(Rectangle())
            #endif
        }
    }

    private var importHistory: some View {
        Group {
            if historyLoading {
                CenteredProgress(title: "Loading imports")
            } else {
                List {
                    if let historyProblem {
                        Text(historyProblem)
                        Button("Try again") { Task { await loadHistory() } }
                    } else if history.isEmpty {
                        Text("No imports yet.").foregroundStyle(.secondary)
                    } else {
                        ForEach(history) { entry in
                            Button {
                                viewingHistory = false
                                show(entry)
                            } label: {
                                VStack(alignment: .leading) {
                                    Text("@\(entry.username)")
                                    if let date = ISO8601DateFormatter().date(from: entry.startedAt) {
                                        Text(DateFormatter.localizedString(from: date, dateStyle: .medium, timeStyle: .short))
                                            .font(.footnote).foregroundStyle(.secondary)
                                    }
                                    if entry.active == true {
                                        Text("In progress").font(.footnote).foregroundStyle(.secondary)
                                    }
                                }
                            }.accessibilityAddTraits(current?.id == entry.id ? AccessibilityTraits.isSelected : [])
                        }
                    }
                }
            }
        }
        .navigationTitle("Import history").inlineTitle()
        .task { await loadHistory() }
    }

    private func boardPicker(_ boards: [PinterestBoard]) -> some View {
        Section {
            if boards.isEmpty {
                Text("No public boards found.")
            } else {
                Button(selected.count == boards.count ? "Deselect all" : "Select all") {
                    selected = selected.count == boards.count ? [] : Set(boards.map { $0.id })
                }
                ForEach(boards) { board in
                    let isSelected = selected.contains(board.id)
                    Button {
                        if isSelected { selected.remove(board.id) } else { selected.insert(board.id) }
                    } label: {
                        HStack {
                            VStack(alignment: .leading, spacing: 2) {
                                Text(board.name)
                                Text(board.pinCount == 1 ? "1 pin" : "\(board.pinCount) pins")
                                    .font(.footnote).foregroundStyle(.secondary)
                            }
                            Spacer()
                            if isSelected { Image(systemName: "checkmark").accessibilityHidden(true) }
                        }
                    }
                    .accessibilityAddTraits(isSelected ? AccessibilityTraits.isSelected : [])
                    .accessibilityIdentifier("pinterestBoard." + board.id)
                }
            }
            Button("Use a different profile or link") {
                profile = nil
                problem = nil
            }
        } header: {
            Text("Select boards · \(selected.count) of \(boards.count)")
        } footer: {
            Text("Each board becomes a collection, with its Pinterest sections inside it.")
        }
    }

    private func progress(_ entry: PinterestImportSession) -> some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 16) {
                Text("@\(entry.username)").font(.subheadline).foregroundStyle(.secondary)
                if let problem { Text(problem) }
                importCard {
                    VStack(alignment: .leading, spacing: 8) {
                        if let statusProblem {
                            Text(statusProblem)
                            Button("Reload status") { statusRevision += 1 }
                        } else if let jobs, !jobs.isEmpty {
                            results(jobs)
                        } else if !busy && !pending.isEmpty {
                            Text("Some boards still need to be queued.")
                        } else {
                            ProgressView()
                                .frame(maxWidth: .infinity, minHeight: 44)
                                .accessibilityLabel(busy ? "Preparing import" : "Loading import")
                        }
                        if !pending.isEmpty && !busy {
                            Button("Continue setup") { Task { await submit() } }
                        }
                        if let notice { Text(notice).foregroundStyle(.secondary) }
                        if let jobs, !jobs.isEmpty {
                            DisclosureGroup("View board details") {
                                VStack(spacing: 8) {
                                    ForEach(jobs) { job in boardCard(job) }
                                }.padding(.top, 8)
                            }
                            .padding(.top, 4)
                        }
                    }
                }

                if let jobs, !jobs.isEmpty {
                    if jobs.contains(where: { $0.active }) {
                        Text("Imports continue in the background.").font(.footnote).foregroundStyle(.secondary)
                    }
                    if pending.isEmpty && !jobs.contains(where: { $0.active }) {
                        HStack {
                            Spacer(minLength: 0)
                            Button("Start new import") {
                                current = nil
                                profile = nil
                                input = ""
                                problem = nil
                            }.sheetConfirmationStyle()
                        }
                    }
                }
                if pending.isEmpty {
                    importCard { historyButton.buttonStyle(.plain) }
                }
            }
            .padding(16)
        }
    }

    @ViewBuilder private func results(_ jobs: [PinterestImportJob]) -> some View {
        let saved = jobs.reduce(0) { $0 + $1.done }
        let active = jobs.filter { $0.active }
        let total = jobs.reduce(0) { $0 + $1.total }
        if !active.isEmpty {
            let hasTotal = total > 0 && !active.contains(where: { $0.status == "listing" })
            let retrying = active.contains(where: { $0.phase == "retrying" })
            if hasTotal {
                Text("\(saved) / \(total)")
                    .font(.title2.weight(.semibold))
                    .accessibilityLabel("\(saved) of \(total) images saved")
                ProgressView(value: Double(saved), total: Double(total))
                    .progressViewStyle(.linear).accessibilityHidden(true)
            } else {
                ProgressView()
                    .frame(maxWidth: .infinity, minHeight: 44)
                    .accessibilityLabel(retrying ? "Retrying Pinterest" : "Reading your boards")
            }
            if active.contains(where: { $0.phase == "reconnect" }) {
                Text("Reconnect your Currents account to continue this import.").foregroundStyle(.secondary)
                Button("Reconnect account") { reconnecting = true }
            } else if active.contains(where: { $0.phase == "waiting" }) {
                Text("Waiting for uploads to resume automatically.").font(.subheadline).foregroundStyle(.secondary)
            } else if hasTotal {
                Text(retrying ? "Retrying Pinterest…" : "Saving images…").font(.subheadline).foregroundStyle(.secondary)
            }
        } else {
            HStack(spacing: 12) {
                Text(saved == 1 ? "1 image saved" : "\(saved) images saved").font(.title2.weight(.semibold))
                Spacer(minLength: 0)
                if pending.isEmpty && jobs.allSatisfy({ $0.completed }) {
                    completionIcon.accessibilityHidden(true)
                }
            }
            if pending.isEmpty {
                let missing = jobs.reduce(0) { $0 + $1.missing }
                if missing > 0 {
                    missingSaves(missing)
                } else if jobs.contains(where: { $0.listingIncomplete }) {
                    Text("Pinterest stopped returning saves before the import finished.")
                } else if jobs.contains(where: { $0.failed > 0 || $0.outcome == "failed" }) {
                    Text(saved == 0 ? "No images could be saved." : "Some images couldn’t be saved.")
                } else if jobs.contains(where: { $0.unsupported > 0 }) {
                    Text("Some pins didn’t include a supported image.")
                } else if jobs.contains(where: { $0.listed == nil }) {
                    Text("This older import can be checked for missing images.")
                } else {
                    Text(saved > 0 ? "Import complete." : "No images were found in these boards.")
                }
                if !retryUnavailable && jobs.contains(where: { $0.canRetry }) {
                    Button("Retry missing images") { Task { await retry() } }
                }
            }
        }
    }

    private var completionIcon: some View {
        Image(systemName: "checkmark.circle.fill")
            .font(.system(size: 28))
            .foregroundStyle(Color.green)
            .frame(width: 32, height: 32)
    }

    private func importCard<Content: View>(@ViewBuilder content: () -> Content) -> some View {
        let shape = RoundedRectangle(cornerRadius: 16)
        return content()
            .frame(maxWidth: .infinity, alignment: .leading)
            .padding(16)
            .background(CurrentsStyle.surface, in: shape)
            .overlay { shape.strokeBorder(CurrentsStyle.ink.opacity(0.10), lineWidth: 1).allowsHitTesting(false) }
    }

    private func boardCard(_ job: PinterestImportJob) -> some View {
        let listing = job.status == "listing"
        let fraction = job.total > 0 ? CGFloat(job.done) / CGFloat(job.total) : 0.0
        return importCard {
            HStack(alignment: .center, spacing: 16) {
                VStack(alignment: .leading, spacing: 4) {
                    Text(job.boardName).font(.headline)
                    Group {
                        Text(listing ? "Reading board…" : "\(job.done) / \(job.total) saved")
                        if job.missing > 0 { missingSaves(job.missing) }
                        if job.listingIncomplete && job.missing == 0 { Text("Pinterest’s listing stopped early.") }
                        if job.failed > 0 { Text("\(job.failed) images couldn’t be saved.") }
                        if job.unsupported > 0 { Text("\(job.unsupported) pins without a supported image.") }
                    }.foregroundStyle(.secondary)
                }.font(.subheadline)
                Spacer(minLength: 0)
                if job.completed {
                    completionIcon.accessibilityLabel("Board import complete")
                } else if job.active {
                    Group {
                        if listing || job.total == 0 {
                            ProgressView()
                        } else {
                            ZStack {
                                Circle().strokeBorder(CurrentsStyle.ink.opacity(0.15), lineWidth: 3)
                                if fraction > 0 {
                                    Circle().trim(from: 0, to: fraction)
                                        .stroke(CurrentsStyle.ink, style: StrokeStyle(lineWidth: 3, lineCap: .round))
                                        .rotationEffect(.degrees(-90))
                                        .padding(1.5)
                                }
                            }
                        }
                    }
                    .frame(width: 32, height: 32)
                    .accessibilityHidden(true)
                }
            }
        }
    }

    private func missingSaves(_ count: Int) -> Text {
        Text(count == 1 ? "Pinterest didn’t return 1 save." : "Pinterest didn’t return \(count) saves.")
    }

    private func show(_ entry: PinterestImportSession) {
        current = entry
        jobs = nil
        problem = nil
        statusProblem = nil
        notice = nil
        retryUnavailable = false
        statusRevision += 1
    }

    private func loadHistory() async {
        historyLoading = true
        historyProblem = nil
        defer { if !Task.isCancelled { historyLoading = false } }
        do {
            let entries = try await session.api.importSessions()
            try Task.checkCancellation()
            history = entries
        } catch {
            if !Task.isCancelled { historyProblem = session.message(for: error) }
        }
    }

    private func loadBoards() async {
        guard !busy, !trimmedInput.isEmpty else { return }
        busy = true
        problem = nil
        defer { busy = false }
        do {
            let result = try await session.api.pinterestBoards(trimmedInput)
            profile = result
            selected = Set((result.boards ?? []).map { $0.id })
        } catch {
            problem = session.message(for: error)
        }
    }

    private func submit() async {
        guard !busy, session.viewer?.did == viewerDID, let profile else { return }
        busy = true
        problem = nil
        defer { busy = false }
        do {
            if pending.isEmpty {
                var targets: [PinterestImportTarget] = []
                for board in (profile.boards ?? []) where selected.contains(board.id) {
                    var sections: [PinterestSection] = []
                    do { sections = try await session.api.pinterestSections(board) }
                    catch APIError.unauthorized { throw APIError.unauthorized }
                    catch {
                        // Pinterest can still list the whole board when its sections are unavailable.
                    }
                    targets.append(PinterestImportTarget(board: board, section: nil, filterSectionPins: !sections.isEmpty))
                    for section in sections {
                        targets.append(PinterestImportTarget(board: board, section: section, filterSectionPins: false))
                    }
                }
                guard !targets.isEmpty else { return }
                destinations = [:]
                queuedCount = 0
                queueAttempted = false
                pending = targets
                show(PinterestImportSession(sessionId: UUID().uuidString.lowercased(), username: profile.username,
                                            startedAt: ISO8601DateFormatter().string(from: Date())))
            }
            guard let current else { return }
            while let target = pending.first {
                guard session.viewer?.did == viewerDID else { return }
                let uri: String
                if let created = destinations[target.key] {
                    uri = created
                } else {
                    let parent = target.section == nil ? "" : destinations[target.rootKey] ?? ""
                    let item = try await session.api.createCollection(target.name, parent: parent,
                        description: "Imported from Pinterest by @\(current.username) (https://www.pinterest.com\(target.sourceURL))")
                    nav.newCollections[item.uri] = item
                    destinations[target.key] = item.uri
                    uri = item.uri
                }

                // A lost response can leave the last job queued. This client creates jobs serially
                // under its own session ID, so a newer job count acknowledges that request.
                let alreadyQueued = queueAttempted ? try await session.api.importJobs(current.id).count > queuedCount : false
                if !alreadyQueued {
                    queueAttempted = true
                    try await session.api.queuePinterestImport(target, session: current, destination: uri)
                }
                queuedCount += 1
                queueAttempted = false
                pending.removeFirst()
            }
        } catch {
            problem = session.message(for: error)
        }
    }

    private func poll(_ id: String) async {
        statusProblem = nil
        while !Task.isCancelled && current?.id == id && session.viewer?.did == viewerDID {
            do {
                let updated = try await session.api.importJobs(id)
                try Task.checkCancellation()
                guard current?.id == id, !busy else { return }
                jobs = updated
                if !updated.contains(where: { $0.active }) { return }
                try await Task.sleep(nanoseconds: 3_000_000_000)
            } catch {
                if !Task.isCancelled && current?.id == id && !busy { statusProblem = session.message(for: error) }
                return
            }
        }
    }

    private func retry() async {
        guard !busy, let current else { return }
        busy = true
        problem = nil
        notice = nil
        defer { busy = false }
        do {
            let result = try await session.api.retryImport(current.id)
            retryUnavailable = result.retried == 0
            if result.skipped > 0 { notice = "Some destination collections were removed." }
            else if result.retried == 0 { notice = "There are no images left to retry." }
        } catch {
            problem = session.message(for: error)
        }
    }
}
