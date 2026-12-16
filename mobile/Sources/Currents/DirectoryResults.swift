import SwiftUI

struct ActorsPage: Decodable {
    let actors: [Actor]
    let cursor: String?
}

struct SearchCollectionRow: View {
    let item: CollectionItem
    @Environment(Session.self) private var session

    var body: some View {
        HStack(spacing: 12) {
            CollectionThumbnail(item: item, prefs: session.prefs, size: 40)
            VStack(alignment: .leading) {
                Text(item.name)
                if let author = item.author {
                    Text("@" + author.handle).font(.caption).foregroundStyle(.secondary)
                }
            }
        }
        .frame(minHeight: 44)
    }
}

struct DirectoryResults: View {
    let query: String
    let type: String
    @Environment(MobileNavigation.self) private var nav
    @Environment(Session.self) private var session
    @State private var collections: [CollectionItem] = []
    @State private var actors: [Actor] = []
    @State private var cursor: String?
    @State private var busy = false
    @State private var error: String?

    var body: some View {
        List {
            ForEach(collections) { item in
                Button { nav.openCollection(item) } label: { SearchCollectionRow(item: item) }
            }
            ForEach(actors, id: \.did) { actor in
                Button { nav.openProfile(actor) } label: {
                    ActorDirectoryRow(actor: actor)
                }
            }
            if let error { Text(error) }
            if busy {
                if !actors.isEmpty || !collections.isEmpty { ProgressView() }
            } else if cursor != nil || error != nil { Button("Load results") { Task { await load() } } }
            else if collections.isEmpty && actors.isEmpty { Text("No results.") }
        }
        .overlay {
            if busy && actors.isEmpty && collections.isEmpty { CenteredProgress(title: "Loading results") }
        }
        .task { if actors.isEmpty && collections.isEmpty { await load() } }
    }

    private func load() async {
        guard !busy else { return }
        busy = true
        defer { busy = false }
        do {
            var args = [URLQueryItem(name: "q", value: query)]
            if let cursor { args.append(URLQueryItem(name: "cursor", value: cursor)) }
            let endpoint = type == "users" ? "actor.searchActors" : "feed.searchCollections"
            let data = try await session.api.request("/xrpc/is.currents." + endpoint, query: args)
            if type == "users" {
                let page = try JSONDecoder().decode(ActorsPage.self, from: data)
                actors.append(contentsOf: page.actors); cursor = page.cursor
            } else {
                let page = try JSONDecoder().decode(CollectionsPage.self, from: data)
                collections.append(contentsOf: page.collections); cursor = page.cursor
            }
            error = nil
        } catch { self.error = session.message(for: error) }
    }
}

struct ActorLibrary: View {
    let actor: Actor
    @Environment(Session.self) private var session
    @Environment(MobileNavigation.self) private var nav
    @State private var items: [CollectionItem] = []
    @State private var tab = "Collections"
    @State private var loading = true
    @State private var requestVersion = 0
    @State private var problem: String?

    @State private var safetyAction = ""
    @State private var showsCompactTitle = false
    #if os(iOS) && !SKIP
    @State private var profileTabsPinned = false
    #endif
    @State private var profile: Actor?
    @State private var profileProblem: String?
    private var displayedActor: Actor { session.viewer?.did == actor.did ? actor : profile ?? actor }
    private var title: String { displayedActor.displayName ?? displayedActor.handle }
    private var handle: String { "@" + displayedActor.handle }
    private var following: String { nav.activityFollowEdits[actor.did] ?? displayedActor.viewer?.following ?? "" }

    var body: some View {
        Group {
            if profile?.viewer?.blocking != nil || profile?.viewer?.blockedBy == true {
                Text("This profile is unavailable.").foregroundStyle(.secondary)
            } else {
                titledContent
                    .toolbar {
                        if session.viewer?.did != actor.did {
                            ToolbarItem(placement: .primaryAction) {
                                Menu { AccountSafetyActions(actor: actor, action: $safetyAction) } label: {
                                    Label("Profile options", systemImage: "ellipsis")
                                }
                            }
                        }
                    }
            }
        }
        .task(id: actor.did) { await load() }
        .task(id: actor.did) { await loadProfile() }
        .sheet(isPresented: Binding(get: { !safetyAction.isEmpty }, set: { if !$0 { safetyAction = "" } })) {
            AccountSafetySheet(actor: actor, action: safetyAction)
        }
    }

    @ViewBuilder private var titledContent: some View {
        #if os(iOS) && !SKIP
        let page = content.navigationBarTitleDisplayMode(.inline)
        if #available(iOS 26, *) {
            page.navigationTitle(showsCompactTitle ? title : "")
                .safeAreaBar(edge: .top, spacing: 0) {
                    if profileTabsPinned { profileTabBar(identifier: "profilePinnedTabs") }
                }
                .toolbar {
                    if showsCompactTitle {
                        ToolbarItem(placement: .title) { compactIdentity }
                    }
                }
        } else if #available(iOS 18, *) {
            page.navigationTitle(showsCompactTitle ? title : "")
                .toolbar {
                    if showsCompactTitle {
                        ToolbarItem(placement: .principal) { compactIdentity }
                    }
                }
        } else {
            page.navigationTitle(title)
        }
        #else
        content
        #endif
    }

    #if os(iOS) && !SKIP
    private var compactIdentity: some View {
        HStack(spacing: 7) {
            ActorAvatar(actor: displayedActor, size: 28)
            Text(title)
                .font(.subheadline.weight(.semibold))
                .lineLimit(1)
                .accessibilityAddTraits(.isHeader)
        }
    }

    @ViewBuilder private var scrollTrackedProfileHeader: some View {
        if #available(iOS 18, *) {
            profileHeader.onScrollVisibilityChange(threshold: 0.01) { visible in
                profileTabsPinned = !visible
            }
        } else {
            profileHeader
        }
    }
    #endif

    @ViewBuilder private var content: some View {
        if tab == "Unsorted" {
            #if os(iOS) && !SKIP
            let header = AnyView(scrollTrackedProfileHeader.padding(.horizontal, 12))
            #else
            let header = AnyView(profileHeader.padding(.horizontal, 12))
            #endif
            Gallery(endpoint: "getUnsortedSaves",
                    query: [URLQueryItem(name: "actor", value: actor.did)],
                    empty: "No unsorted images.",
                    header: header,
                    pinnedHeader: AnyView(inlineProfileTabs),
                    refreshHeader: { await loadProfile() })
        } else {
            let roots = items.map { nav.collectionDetails(for: $0) }
                .filter { ($0.parentUri ?? "").isEmpty && !nav.isCollectionDeleted($0) }
            #if SKIP
            ComposeView { context in
                ProfileCollectionsGrid(context, items: roots,
                    header: AnyView(profileHeader), tabs: AnyView(profileTabs),
                    footer: AnyView(collectionStatus(isEmpty: roots.isEmpty)),
                    refreshing: loading, onRefresh: { Task { await refreshCollections() } },
                    card: { item in AnyView(CollectionCover(item: item)) })
            }
            #else
            RefreshableScrollView(refresh: refreshCollections, softTopEdge: true) {
                LazyVStack(spacing: 0, pinnedViews: [.sectionHeaders]) {
                    #if os(iOS)
                    scrollTrackedProfileHeader.padding(.horizontal, 12)
                    #else
                    profileHeader.padding(.horizontal, 12)
                    #endif
                    Section {
                        VStack(spacing: 16) {
                            CollectionGrid(items: roots)
                            collectionStatus(isEmpty: roots.isEmpty)
                        }
                        .padding(.top, 12)
                    } header: {
                        inlineProfileTabs
                    }
                }
                .padding(.bottom, 16)
            }
            #endif
        }
    }

    private func refreshCollections() async {
        await load(reload: true)
        await loadProfile()
    }

    @ViewBuilder private func collectionStatus(isEmpty: Bool) -> some View {
        if loading { ProgressView("Loading collections") }
        else if let problem {
            Text(problem)
            Button("Try again") { Task { await load() } }
        } else if isEmpty {
            Text("No collections yet.").foregroundStyle(.secondary)
        }
    }

    private var profileHeader: some View {
        let metadata = profile ?? actor
        let banner = metadata.banner.flatMap { ImageContent.url($0, width: 1200) }
        return VStack(alignment: .leading, spacing: 10) {
            VStack(alignment: .leading, spacing: 0) {
                if let banner {
                    CurrentsStyle.muted.aspectRatio(3, contentMode: .fit)
                        .overlay {
                            AsyncImage(url: banner) { image in
                                image.resizable().scaledToFill()
                            } placeholder: { Color.clear }
                        }
                        .clipShape(RoundedRectangle(cornerRadius: 16))
                        .accessibilityLabel("Profile banner")
                }
                profileIdentity(overlap: banner == nil ? 0.0 : 32.0, pronouns: metadata.pronouns)
            }
            HStack(spacing: 8) {
                followListButton("Followers", count: followerCount, followers: true)
                Text("·").accessibilityHidden(true)
                followListButton("Following", count: metadata.followsCount, followers: false)
                if session.viewer?.did != actor.did, profile != nil {
                    let isFollowing = !following.isEmpty
                    Button {
                        Task {
                            profileProblem = nil
                            do { try await nav.toggleFollow(actor.did, existing: following, session: session) }
                            catch { profileProblem = session.message(for: error) }
                        }
                    } label: {
                        if isFollowing {
                            Label("Following", systemImage: "checkmark")
                        } else {
                            Text("Follow")
                        }
                    }
                    .buttonStyle(.borderedProminent)
                    .tint(isFollowing ? CurrentsStyle.muted : CurrentsStyle.fill)
                    .foregroundStyle(isFollowing ? CurrentsStyle.ink : CurrentsStyle.surface)
                    .accessibilityHint(isFollowing ? Text("Unfollow") : Text(""))
                    .disabled(nav.changingActivityFollows.contains(actor.did))
                    .fixedSize(horizontal: true, vertical: false)
                    .padding(.leading, 10)
                }
            }
            .font(.subheadline)
            .foregroundStyle(.secondary)
            if let bio = metadata.description, !bio.isEmpty {
                Text(bio)
                    .font(.body)
                    .fixedSize(horizontal: false, vertical: true)
                    .frame(maxWidth: .infinity, alignment: .leading)
            }
            if let profileProblem {
                Text(profileProblem).font(.footnote)
                Button("Retry profile") { Task { await loadProfile() } }
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(.vertical, 8)
    }

    private var profileTabs: some View { profileTabBar(identifier: "profileTabs") }

    private func profileTabBar(identifier: String) -> some View {
        floatingProfilePicker(identifier: identifier)
            .padding(.horizontal, 12)
            .padding(.vertical, 8)
            .frame(maxWidth: .infinity)
    }

    @ViewBuilder private var inlineProfileTabs: some View {
        #if os(iOS) && !SKIP
        if #available(iOS 26, *) {
            Group {
                if profileTabsPinned { profileTabs.hidden().accessibilityHidden(true) }
                else { profileTabs }
            }
            .onChange(of: tab) { _, _ in profileTabsPinned = false }
        } else {
            profileTabs
        }
        #else
        profileTabs
        #endif
    }

    @ViewBuilder private func floatingProfilePicker(identifier: String) -> some View {
        let picker = Picker("Profile content", selection: $tab) {
            Text("Collections").tag("Collections")
            Text("Unsorted").tag("Unsorted")
        }
        .pickerStyle(.segmented)
        .fixedSize(horizontal: true, vertical: false)
        .accessibilityIdentifier(identifier)

        #if SKIP
        picker.background(CurrentsStyle.surface.clipShape(Capsule()))
        #else
        if #available(iOS 26, macOS 26, *) {
            picker.glassEffect(.regular.interactive())
        } else {
            picker.background(.regularMaterial, in: Capsule())
        }
        #endif
    }

    @ViewBuilder private func profileIdentity(overlap: CGFloat, pronouns: String?) -> some View {
        let row = identityRow(overlap: overlap, pronouns: pronouns)
        #if os(iOS) && !SKIP
        if #available(iOS 18, *) {
            row.onScrollVisibilityChange(threshold: 0.1) { visible in
                showsCompactTitle = !visible
            }
        } else {
            row
        }
        #else
        row
        #endif
    }

    private func identityRow(overlap: CGFloat, pronouns: String?) -> some View {
        let subtitle = [handle, pronouns ?? ""].filter { !$0.isEmpty }.joined(separator: " · ")
        return HStack(alignment: .top, spacing: 10) {
            ActorAvatar(actor: displayedActor, size: 88)
                .padding(2)
                .background(CurrentsStyle.surface.clipShape(Circle()))
                .padding(.leading, 3)
            VStack(alignment: .leading, spacing: 2) {
                Text(title).font(.title.bold()).accessibilityAddTraits(.isHeader)
                Text(subtitle).font(.subheadline).foregroundStyle(.secondary)
            }
            .padding(.top, overlap + 8)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(.top, -overlap)
    }

    private var followerCount: Int? {
        guard let count = profile?.followersCount ?? actor.followersCount else { return nil }
        let indexed = !(displayedActor.viewer?.following ?? "").isEmpty
        return max(0, count + (following.isEmpty ? 0 : 1) - (indexed ? 1 : 0))
    }

    private func followListButton(_ title: String, count: Int?, followers: Bool) -> some View {
        Button {
            nav.openFollowList(actor.did, followers: followers)
        } label: {
            Group {
                if let count {
                    let number = Text(count.formatted()).fontWeight(.semibold)
                    let label = followers && count == 1 ? "Follower" : title
                    Text("\(number) \(label)")
                } else {
                    Text(title)
                }
            }
            .frame(minHeight: 44)
        }
    }

    private func loadProfile() async {
        profileProblem = nil
        do {
            let value = try await session.api.profile(actor.did)
            try Task.checkCancellation()
            profile = value
        } catch { if !Task.isCancelled { profileProblem = session.message(for: error) } }
    }

    private func load(reload: Bool = false) async {
        requestVersion += 1
        let version = requestVersion
        loading = true
        defer { if requestVersion == version { loading = false } }
        do {
            let indexed = try await session.api.collections(actor.did, reload: reload)
            try Task.checkCancellation()
            guard requestVersion == version else { return }
            items = indexed
            problem = nil
        } catch {
            if !Task.isCancelled && requestVersion == version { problem = session.message(for: error) }
        }
    }
}

struct CollectionGrid: View {
    let items: [CollectionItem]

    var body: some View {
        LazyVGrid(columns: [GridItem(.adaptive(minimum: 146), spacing: 12, alignment: .top)], alignment: .leading, spacing: 20) {
            ForEach(items) { item in CollectionCover(item: item) }
        }.padding(.horizontal, 12)
    }
}

struct CollectionCover: View {
    let item: CollectionItem
    var thumbnailWidth: CGFloat? = nil
    @Environment(MobileNavigation.self) private var nav
    @Environment(Session.self) private var session

    var body: some View {
        if nav.mode == .organize {
            CollectionActions(item: item, sectionCount: item.sectionCount ?? 0, longPress: true) { _ in
                cover
            }
        } else {
            cover
        }
    }

    private var cover: some View {
        Button { nav.openCollection(item) } label: {
            artwork
            #if !SKIP
                .contentShape(Rectangle())
            #endif
        }
            .buttonStyle(.plain)
            .accessibilityIdentifier("collectionCover")
    }

    private var artwork: some View {
        let prefs = session.prefs
        let previews = (item.previews ?? []).filter { prefs.visibility(labels: $0.labels ?? []) != "hide" }
        return VStack(alignment: .leading, spacing: 4) {
            GeometryReader { geometry in
                let side = (geometry.size.width - 2.0) / 2.0
                VStack(spacing: 2) {
                    ForEach(0..<2, id: \.self) { row in
                        HStack(spacing: 2) {
                            ForEach(0..<2, id: \.self) { col in
                                let index = row * 2 + col
                                CurrentsStyle.muted.frame(width: side, height: side).overlay {
                                    if index < previews.count {
                                        let preview = previews[index]
                                        if prefs.visibility(labels: preview.labels ?? []) == "blur" {
                                            Image(systemName: "eye.slash").foregroundStyle(.secondary)
                                        } else {
                                            AsyncImage(url: ImageContent.url(preview.url, width: 384)) { image in
                                                image.resizable().scaledToFill()
                                            } placeholder: { Color.clear }
                                        }
                                    }
                                }.clipped()
                            }
                        }
                    }
                }
            }
                .aspectRatio(1, contentMode: .fit)
                .frame(height: thumbnailWidth)
                .clipShape(RoundedRectangle(cornerRadius: 10))
                .accessibilityHidden(true)
            HStack(alignment: .top, spacing: 5) {
                Text(nav.collectionDetails(for: item).name)
                    .font(.headline)
                    .lineLimit(2)
                    .truncationMode(.tail)
                    .fixedSize(horizontal: false, vertical: true)
                if nav.collectionDetails(for: item).viewer?.pinned == true {
                    Image("CollectionPin", bundle: .module).renderingMode(.template).resizable()
                        .scaledToFit().frame(width: 14, height: 14)
                        .padding(.top, 4)
                        .accessibilityLabel("Pinned")
                }
            }
            let sections = item.sectionCount ?? 0
            if item.saveCount != nil || sections > 0 {
                let count = item.saveCount ?? 0
                let saves = count == 1 ? "1 save" : "\(count) saves"
                let sectionCount = sections == 1 ? "1 section" : "\(sections) sections"
                Text(sections > 0 ? "\(saves) · \(sectionCount)" : saves)
                    .font(.caption).foregroundStyle(.secondary)
                    .fixedSize(horizontal: false, vertical: true)
            }
        }.frame(maxWidth: .infinity, alignment: .leading)
    }
}

struct ActorDirectoryRow: View {
    let actor: Actor

    var body: some View {
        HStack(spacing: 12) {
            ActorAvatar(actor: actor, size: 40)
            VStack(alignment: .leading) {
                Text(actor.displayName ?? actor.handle)
                Text("@\(actor.handle)").font(.caption).foregroundStyle(.secondary)
            }
        }
        .frame(minHeight: 44)
    }
}

struct ActorFollowList: View {
    let route: FollowListRoute
    @Environment(Session.self) private var session
    @Environment(MobileNavigation.self) private var nav
    @State private var actors: [Actor] = []
    @State private var cursor: String?
    @State private var busy = false
    @State private var loaded = false
    @State private var problem: String?

    private struct Page: Decodable {
        let followers: [Actor]?
        let follows: [Actor]?
        let cursor: String?
    }

    var body: some View {
        List {
            ForEach(actors, id: \.did) { actor in
                Button { nav.openProfile(actor) } label: { ActorDirectoryRow(actor: actor) }
            }
            if busy { ProgressView() }
            else if let problem {
                Text(problem)
                Button("Try again") { Task { await load() } }
            } else if cursor != nil {
                Button("Load more") { Task { await load() } }
            } else if loaded && actors.isEmpty {
                Text(route.followers ? "No followers yet." : "No accounts followed yet.").foregroundStyle(.secondary)
            }
        }
        .navigationTitle(route.followers ? "Followers" : "Following").inlineTitle()
        .task { if !loaded { await load() } }
    }

    private func load() async {
        guard !busy else { return }
        busy = true
        defer { busy = false }
        do {
            var query = [URLQueryItem(name: "actor", value: route.did)]
            if let cursor { query.append(URLQueryItem(name: "cursor", value: cursor)) }
            let endpoint = route.followers ? "getFollowers" : "getFollows"
            let data = try await session.api.request("/xrpc/is.currents.graph." + endpoint, query: query, reload: true)
            let page = try JSONDecoder().decode(Page.self, from: data)
            try Task.checkCancellation()
            let seen = Set(actors.map { $0.did })
            actors.append(contentsOf: (page.followers ?? page.follows ?? []).filter { !seen.contains($0.did) })
            cursor = page.cursor?.isEmpty == true ? nil : page.cursor
            problem = nil
            loaded = true
        } catch { if !Task.isCancelled { problem = session.message(for: error) } }
    }
}
